package operations

import (
	"context"
	"encoding/json"

	"github.com/Juan-Barraza/refineryguard-core/internal/inventory"
)

func (s Store) ReadAlert(ctx context.Context, v inventory.Viewer, id string) (json.RawMessage, error) {
	var result json.RawMessage
	err := s.DB.QueryRow(ctx, `
        INSERT INTO core.alert_reads AS ar(user_id,alert_id)
        SELECT $1::text::uuid,id FROM core.visible_alerts($1::text::uuid,$2,$3) WHERE id=$4::text::uuid
        ON CONFLICT (user_id,alert_id) DO UPDATE SET read_at=ar.read_at
        RETURNING jsonb_build_object('id',alert_id,'read_at',read_at)
    `, v.ID, v.Role, v.Monitor, id).Scan(&result)
	return result, translate(err)
}
