package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalidCredentials = errors.New("credenciales inválidas")
	ErrInvalidSession     = errors.New("sesión inválida o vencida")
)

type RateLimitError struct{ RetryAfter int }

func (RateLimitError) Error() string { return "límite de intentos de inicio de sesión" }

type Profile struct {
	UserID      string   `json:"user_id"`
	DisplayName string   `json:"display_name"`
	Role        string   `json:"role"`
	Permissions []string `json:"permissions"`
	CSRFToken   string   `json:"csrf_token"`
}

func (p Profile) Can(permission string) bool {
	for _, granted := range p.Permissions {
		if granted == permission {
			return true
		}
	}
	return false
}

type Service struct {
	db        *pgxpool.Pool
	emailKey  []byte
	dummyHash string
}

func New(db *pgxpool.Pool, emailKey []byte) *Service {
	return &Service{db: db, emailKey: emailKey, dummyHash: hashPassword(tokenize())}
}

const permittedRoles = "('ADMIN','ADIN','ENGINEERING','PROCUREMENT','WAREHOUSE','MAINTENANCE','MANAGER','AUDITOR')"

func (s *Service) Login(ctx context.Context, identifier, password, peer, prior string) (string, Profile, error) {
	ipHash := sha256.Sum256([]byte(peer))
	if err := s.attempt(ctx, "ip", ipHash[:], 60); err != nil {
		return "", Profile{}, err
	}

	username := NormalizeUsername(identifier)
	email := emailDigest(s.emailKey, identifier)
	lookup := sha256.Sum256([]byte("username:" + username))
	key := lookup[:]
	if email != nil {
		key = email
	}
	var userID, roleID string
	var passwordHash *string
	err := s.db.QueryRow(ctx, `
		SELECT u.id::text,r.id::text,u.password_hash
		FROM core.users u
		JOIN core.user_roles ur ON ur.user_id=u.id
		JOIN core.roles r ON r.id=ur.role_id
		WHERE u.active AND r.code IN `+permittedRoles+`
		AND ((NULLIF($1,'') IS NOT NULL AND lower(u.username)=$1) OR u.email_lookup=$2)
		ORDER BY r.code LIMIT 1`, username, email).Scan(&userID, &roleID, &passwordHash)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", Profile{}, err
	}
	if userID != "" {
		account := sha256.Sum256([]byte("user:" + userID))
		key = account[:]
	}
	if err := s.attempt(ctx, "account", key, 5); err != nil {
		return "", Profile{}, err
	}
	hash := s.dummyHash
	if passwordHash != nil && strings.HasPrefix(*passwordHash, hashParams) {
		hash = *passwordHash
	}
	if !verifyPassword(password, hash) || err != nil || passwordHash == nil || hash == s.dummyHash {
		return "", Profile{}, ErrInvalidCredentials
	}

	token := tokenize()
	var profile Profile
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		result, err := tx.Exec(ctx, `
			INSERT INTO core.sessions(token_hash,user_id,role_id,expires_at)
			SELECT $1,u.id,ur.role_id,now() + ($5::bigint * interval '1 second')
			FROM core.users u JOIN core.user_roles ur ON u.id=ur.user_id
			WHERE u.id=$2::text::uuid AND ur.role_id=$3::text::uuid AND u.active AND u.password_hash=$4`,
			sessionDigest(token), userID, roleID, hash, int64(SessionTTL.Seconds()))
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			return ErrInvalidCredentials
		}
		if old := sessionDigest(prior); old != nil {
			if _, err := tx.Exec(ctx, "DELETE FROM core.sessions WHERE token_hash=$1", old); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM core.login_attempts WHERE kind='account' AND lookup_hash=$1", key); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM core.sessions WHERE expires_at <= now()"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM core.login_attempts WHERE expires_at <= now() - interval '1 day'"); err != nil {
			return err
		}
		profile, err = readProfile(ctx, tx, token)
		return err
	})
	return token, profile, err
}

func (s *Service) attempt(ctx context.Context, kind string, key []byte, limit int) error {
	var attempts, retry int
	err := s.db.QueryRow(ctx, `
		INSERT INTO core.login_attempts AS a (kind,lookup_hash,attempts,expires_at)
		VALUES ($1,$2,1,now()+interval '5 minutes')
		ON CONFLICT (kind,lookup_hash) DO UPDATE SET
			attempts=CASE WHEN a.expires_at<=now() THEN 1 ELSE least(a.attempts+1,$3::integer+1) END,
			expires_at=CASE WHEN a.expires_at<=now() THEN excluded.expires_at ELSE a.expires_at END
		RETURNING attempts,greatest(1,ceil(extract(epoch FROM expires_at - now())))::int`,
		kind, key, limit).Scan(&attempts, &retry)
	if err != nil {
		return err
	}
	if attempts > limit {
		return RateLimitError{RetryAfter: retry}
	}
	return nil
}

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func readProfile(ctx context.Context, db rowQuerier, session string) (Profile, error) {
	var p Profile
	digest := sessionDigest(session)
	if digest == nil {
		return p, ErrInvalidSession
	}
	err := db.QueryRow(ctx, `
		SELECT u.id::text,coalesce(nullif(u.display_name,''),u.username,'Usuario'),r.code,
		       ARRAY(SELECT p.code::text FROM core.role_permissions rp JOIN core.permissions p ON p.id=rp.permission_id
		             WHERE rp.role_id=s.role_id ORDER BY p.code)
		FROM core.sessions s
		JOIN core.users u ON u.id=s.user_id AND u.active
		JOIN core.user_roles ur ON ur.user_id=s.user_id AND ur.role_id=s.role_id
		JOIN core.roles r ON r.id=s.role_id AND r.code IN `+permittedRoles+`
		WHERE s.token_hash=$1 AND s.expires_at>now()`, digest).
		Scan(&p.UserID, &p.DisplayName, &p.Role, &p.Permissions)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrInvalidSession
	}
	if err != nil {
		return p, err
	}
	p.CSRFToken = csrfToken(session)
	return p, nil
}

func (s *Service) Profile(ctx context.Context, session string) (Profile, error) {
	return readProfile(ctx, s.db, session)
}

func (s *Service) Revoke(ctx context.Context, session string) error {
	digest := sessionDigest(session)
	if digest == nil {
		return ErrInvalidSession
	}
	_, err := s.db.Exec(ctx, "DELETE FROM core.sessions WHERE token_hash=$1", digest)
	return err
}

func VerifyCSRF(profile Profile, presented string) bool {
	return subtle.ConstantTimeCompare([]byte(profile.CSRFToken), []byte(presented)) == 1
}

func Provision(ctx context.Context, db *pgxpool.Pool, username, displayName, role, email, password string, emailKey []byte) error {
	username = NormalizeUsername(username)
	displayName = strings.TrimSpace(displayName)
	if username == "" || displayName == "" || len([]rune(displayName)) > 100 {
		return fmt.Errorf("indica usuario y nombre válidos")
	}
	if role != "WAREHOUSE" && role != "ADIN" {
		return fmt.Errorf("el rol debe ser WAREHOUSE o ADIN")
	}
	if len(password) < 12 || len(password) > MaxPasswordBytes {
		return fmt.Errorf("la contraseña debe tener entre 12 y %d bytes", MaxPasswordBytes)
	}
	digest := emailDigest(emailKey, email)
	if email != "" && digest == nil {
		return fmt.Errorf("para agregar correo, indica una dirección válida y configura AUTH_EMAIL_LOOKUP_KEY")
	}
	hash := hashPassword(password)
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var id string
		err := tx.QueryRow(ctx, `
			INSERT INTO core.users (username,display_name,email_lookup,password_hash)
			VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING RETURNING id::text`,
			username, displayName, digest, hash).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("el usuario o su correo ya existe")
		}
		if err != nil {
			return err
		}
		result, err := tx.Exec(ctx, `
			INSERT INTO core.user_roles (user_id,role_id)
			SELECT $1::text::uuid,id FROM core.roles WHERE code=$2`, id, role)
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			return fmt.Errorf("rol no encontrado: aplica la migración 0004")
		}
		return nil
	})
}
