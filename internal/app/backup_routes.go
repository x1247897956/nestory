package app

import (
	"database/sql"
	"net/http"
	"time"

	"noteapp/internal/backup"
	"noteapp/internal/platform/config"
	"noteapp/internal/platform/httpx"
)

func registerBackups(mux *http.ServeMux, db *sql.DB, c config.Config, now func() time.Time) {
	svc := backup.New(db, c.DataDir, now)

	mux.HandleFunc("GET /api/v1/backups", func(w http.ResponseWriter, r *http.Request) {
		v, err := svc.State(r.Context())
		respond(w, http.StatusOK, v, err)
	})

	mux.HandleFunc("PUT /api/v1/backups/settings", func(w http.ResponseWriter, r *http.Request) {
		var in backup.SettingsInput
		if err := httpx.Decode(w, r, &in); err != nil {
			httpx.Fail(w, err)
			return
		}
		v, err := svc.SaveSettings(r.Context(), in)
		respond(w, http.StatusOK, v, err)
	})

	mux.HandleFunc("POST /api/v1/backups/run", func(w http.ResponseWriter, r *http.Request) {
		controller := http.NewResponseController(w)
		_ = controller.SetWriteDeadline(time.Now().Add(5 * time.Minute))
		v, err := svc.Run(r.Context())
		respond(w, http.StatusCreated, v, err)
	})
}
