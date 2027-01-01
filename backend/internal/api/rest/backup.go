package rest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"tsunagu/backend/internal/backup"
	"tsunagu/backend/internal/backup/mihonpb"
	"tsunagu/backend/internal/config"
	"tsunagu/backend/internal/db/sqlcgen"
)

const importTimeout = 30 * time.Minute

type BackupImportHandler struct {
	Q   *sqlcgen.Queries
	DB  *sql.DB
	Cfg *config.Store
	// Imported titles arrive unranked, and unranked titles pass every filter.
	Rerank func()
}

func (h *BackupImportHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxMihonUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "backup upload exceeds the 512 MiB import limit", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid upload", http.StatusBadRequest)
		}
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "missing file field", http.StatusBadRequest)
		return
	}
	defer file.Close()

	if !strings.HasSuffix(strings.ToLower(header.Filename), ".tachibk") {
		http.Error(w, "expected a .tachibk file", http.StatusBadRequest)
		return
	}

	dir := filepath.Join(h.Cfg.Config().DataDir, "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	name := "import-" + time.Now().Format("20060102-150405.000000000") + ".tachibk"
	dest := filepath.Join(dir, name)

	// Never overwrite an existing backup if two imports happen within the same timestamp.
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	written, copyErr := io.Copy(out, io.LimitReader(file, maxMihonUploadBytes+1))
	if cerr := out.Close(); copyErr == nil {
		copyErr = cerr
	}
	if copyErr != nil || written > maxMihonUploadBytes {
		os.Remove(dest)
		if written > maxMihonUploadBytes {
			http.Error(w, "backup upload exceeds the 512 MiB import limit", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "server error", http.StatusInternalServerError)
		}
		return
	}

	b, err := backup.ReadMihonFile(dest)
	if err != nil {
		os.Remove(dest)
		http.Error(w, fmt.Sprintf("invalid backup file: %v", err), http.StatusBadRequest)
		return
	}
	// Not the request's context: a client giving up must not cut the import off.
	ictx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), importTimeout)
	defer cancel()
	res, err := backup.ImportDB(ictx, h.DB, b)
	if err != nil {
		os.Remove(dest)
		http.Error(w, fmt.Sprintf("import failed: %v", err), http.StatusInternalServerError)
		return
	}
	if h.Rerank != nil {
		h.Rerank()
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"mangaImported":      res.MangaImported,
		"mangaSkipped":       res.MangaSkipped,
		"categoriesImported": res.CategoriesImported,
		"trackingImported":   res.TrackingImported,
		"warnings":           res.Warnings,
	})
}


const maxMihonUploadBytes = 512 << 20

// BackupPreviewHandler parses and reconciles a Mihon backup without writing to the
// library or persisting the uploaded file. A stored backup is addressed by basename only.
type BackupPreviewHandler struct {
	DB  *sql.DB
	Cfg *config.Store
}

func (h *BackupPreviewHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxMihonUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		http.Error(w, "invalid preview request", http.StatusBadRequest)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	var decodedBackup *mihonpb.Backup
	var err error
	if name := strings.TrimSpace(r.FormValue("name")); name != "" {
		if filepath.Base(name) != name || strings.ContainsAny(name, "/\\") ||
			!strings.HasSuffix(strings.ToLower(name), ".tachibk") {
			http.Error(w, "invalid backup name", http.StatusBadRequest)
			return
		}
		path := filepath.Join(h.Cfg.Config().DataDir, "backups", name)
		if _, err := os.Stat(path); err != nil {
			http.Error(w, "backup file not found", http.StatusNotFound)
			return
		}
		decodedBackup, err = backup.ReadMihonFile(path)
		if err != nil {
			http.Error(w, fmt.Sprintf("invalid backup file: %v", err), http.StatusBadRequest)
			return
		}
	} else {
		file, header, err := r.FormFile("file")
		if err != nil {
			http.Error(w, "missing file or backup name", http.StatusBadRequest)
			return
		}
		defer file.Close()
		if !strings.HasSuffix(strings.ToLower(header.Filename), ".tachibk") {
			http.Error(w, "expected a .tachibk file", http.StatusBadRequest)
			return
		}
		raw, err := io.ReadAll(io.LimitReader(file, maxMihonUploadBytes+1))
		if err != nil {
			http.Error(w, "could not read backup upload", http.StatusBadRequest)
			return
		}
		if int64(len(raw)) > maxMihonUploadBytes {
			http.Error(w, "backup upload exceeds the 512 MiB preview limit", http.StatusRequestEntityTooLarge)
			return
		}
		decodedBackup, err = backup.ReadMihonBytes(raw)
		if err != nil {
			http.Error(w, fmt.Sprintf("invalid backup file: %v", err), http.StatusBadRequest)
			return
		}
	}

	preview, err := backup.PreviewImport(r.Context(), h.DB, decodedBackup)
	if err != nil {
		http.Error(w, fmt.Sprintf("preview failed: %v", err), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(preview)
}

// DatabaseRestoreHandler stages a database snapshot to replace this one on next start.
type DatabaseRestoreHandler struct {
	Cfg *config.Store
}

func (h *DatabaseRestoreHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Cached-page libraries run to hundreds of MB; stream the part instead of buffering a form.
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "invalid upload", http.StatusBadRequest)
		return
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			http.Error(w, "missing file field", http.StatusBadRequest)
			return
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		err = backup.Stage(r.Context(), h.Cfg.Config().DBPath, part)
		part.Close()
		switch {
		case errors.Is(err, backup.ErrNotTsunagu), errors.Is(err, backup.ErrNewer):
			http.Error(w, err.Error(), http.StatusBadRequest)
		case err != nil:
			http.Error(w, fmt.Sprintf("restore failed: %v", err), http.StatusInternalServerError)
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"restartRequired": true})
		}
		return
	}
}
