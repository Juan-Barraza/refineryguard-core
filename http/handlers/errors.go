package handlers

import (
	"crypto/rand"
	"log"
	"net/http"
)

func writeError(w http.ResponseWriter, status int, code, message string, err error) {
	id := rand.Text()
	if err != nil {
		log.Printf("core request_id=%s code=%s: %v", id, code, err)
	}
	w.Header().Set("X-Request-ID", id)
	writeJSON(w, status, map[string]string{"request_id": id, "code": code, "message": message})
}
