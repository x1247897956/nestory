package transfer

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"noteapp/internal/platform/database"
)

func schemaTestSource(t *testing.T) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := database.Open(context.Background(), filepath.Join(dir, "source.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	stmts := []string{
		"INSERT INTO projects(id,title,created_at,updated_at) VALUES('p1','项目',1,2)",
		"INSERT INTO tasks(id,project_id,title,priority,due_date,reminder,created_at,updated_at) VALUES('t1','p1','任务','high','2026-12-28','1h',3,4)",
		"INSERT INTO events(id,project_id,title,start_at,end_at,reminder,created_at,updated_at) VALUES('e1','p1','会议',1000,2000,'6h',5,6)",
	}
	for _, stmt := range stmts {
		if _, err = db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	return New(db, dir), dir
}

func readArchive(t *testing.T, path string) map[string][]byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name] = data
	}
	return files
}

func rewriteArchive(t *testing.T, files map[string][]byte, mutate func(*manifest, *workspace)) []byte {
	t.Helper()
	var m manifest
	if err := json.Unmarshal(files["manifest.json"], &m); err != nil {
		t.Fatal(err)
	}
	var w workspace
	if err := json.Unmarshal(files["workspace.json"], &w); err != nil {
		t.Fatal(err)
	}
	mutate(&m, &w)
	raw, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	files["workspace.json"] = raw
	sum := sha256.Sum256(raw)
	m.Files["workspace.json"] = fileInfo{Size: int64(len(raw)), SHA256: hex.EncodeToString(sum[:])}
	manifestRaw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	files["manifest.json"] = manifestRaw
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, data := range files {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func dropReminder(w *workspace, table string) {
	for i := range w.Tables {
		if w.Tables[i].Name != table {
			continue
		}
		cols := w.Tables[i].Columns
		idx := -1
		for j, c := range cols {
			if c == "reminder" {
				idx = j
				break
			}
		}
		if idx < 0 {
			return
		}
		w.Tables[i].Columns = append(append([]string{}, cols[:idx]...), cols[idx+1:]...)
		for r, row := range w.Tables[i].Rows {
			w.Tables[i].Rows[r] = append(append([]cell{}, row[:idx]...), row[idx+1:]...)
		}
	}
}

func importInto(t *testing.T, raw []byte) (*string, *string) {
	t.Helper()
	dir := t.TempDir()
	db, err := database.Open(context.Background(), filepath.Join(dir, "target.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = New(db, dir).Import(context.Background(), bytes.NewReader(raw), int64(len(raw))); err != nil {
		t.Fatal(err)
	}
	var eventReminder, taskReminder *string
	if err = db.QueryRow("SELECT reminder FROM events WHERE id='e1'").Scan(&eventReminder); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT reminder FROM tasks WHERE id='t1'").Scan(&taskReminder); err != nil {
		t.Fatal(err)
	}
	return eventReminder, taskReminder
}

func TestExportImportRoundTripReminder(t *testing.T) {
	src, _ := schemaTestSource(t)
	path, err := src.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	files := readArchive(t, path)
	var m manifest
	if err = json.Unmarshal(files["manifest.json"], &m); err != nil {
		t.Fatal(err)
	}
	if m.Schema != 12 {
		t.Fatalf("schema = %d", m.Schema)
	}
	// notification_deliveries must not block import or enter the archive.
	dir := t.TempDir()
	db, err := database.Open(context.Background(), filepath.Join(dir, "target.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("INSERT INTO notification_deliveries(key,kind,fire_at,next_attempt_at) VALUES('k','task_due',1,1)"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if err = New(db, dir).Import(context.Background(), bytes.NewReader(raw), int64(len(raw))); err != nil {
		t.Fatal(err)
	}
	var ev, tk *string
	if err = db.QueryRow("SELECT reminder FROM events WHERE id='e1'").Scan(&ev); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT reminder FROM tasks WHERE id='t1'").Scan(&tk); err != nil {
		t.Fatal(err)
	}
	if ev == nil || *ev != "6h" || tk == nil || *tk != "1h" {
		t.Fatalf("event=%v task=%v", ev, tk)
	}
}

func TestImportSchema10Archive(t *testing.T) {
	src, _ := schemaTestSource(t)
	path, err := src.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	files := readArchive(t, path)
	raw := rewriteArchive(t, files, func(m *manifest, w *workspace) {
		m.Schema = 10
		dropReminder(w, "events")
		dropReminder(w, "tasks")
	})
	ev, _ := importInto(t, raw)
	if ev == nil || *ev != "none" {
		t.Fatalf("event reminder = %v", ev)
	}
}

func TestImportSchema11Archive(t *testing.T) {
	src, _ := schemaTestSource(t)
	path, err := src.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	files := readArchive(t, path)
	raw := rewriteArchive(t, files, func(m *manifest, w *workspace) {
		m.Schema = 11
		dropReminder(w, "events")
	})
	ev, tk := importInto(t, raw)
	if ev == nil || *ev != "none" || tk == nil || *tk != "1h" {
		t.Fatalf("event=%v task=%v", ev, tk)
	}
}

func TestImportSchema10RejectsOtherDiff(t *testing.T) {
	src, _ := schemaTestSource(t)
	path, err := src.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	files := readArchive(t, path)
	raw := rewriteArchive(t, files, func(m *manifest, w *workspace) {
		m.Schema = 10
		dropReminder(w, "events")
		dropReminder(w, "tasks")
		for i := range w.Tables {
			if w.Tables[i].Name != "tasks" {
				continue
			}
			idx := -1
			for j, c := range w.Tables[i].Columns {
				if c == "priority" {
					idx = j
					break
				}
			}
			w.Tables[i].Columns = append(w.Tables[i].Columns[:idx], w.Tables[i].Columns[idx+1:]...)
			for r, row := range w.Tables[i].Rows {
				w.Tables[i].Rows[r] = append(row[:idx], row[idx+1:]...)
			}
		}
	})
	dir := t.TempDir()
	db, err := database.Open(context.Background(), filepath.Join(dir, "target.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = New(db, dir).Import(context.Background(), bytes.NewReader(raw), int64(len(raw))); err == nil {
		t.Fatal("unexpected schema 10 differences accepted")
	}
}

func TestExportExcludesNotificationSettingsAndImportPreservesLocalSettings(t *testing.T) {
	ctx := context.Background()
	srcDir := t.TempDir()
	srcDB, err := database.Open(ctx, filepath.Join(srcDir, "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer srcDB.Close()
	for _, stmt := range []string{
		"INSERT INTO projects(id,title,created_at,updated_at) VALUES('p1','项目',1,2)",
		"INSERT INTO notification_settings(id,enabled,smtp_host,smtp_port,smtp_security,smtp_username,smtp_password,smtp_from,notify_to,public_url,updated_at) VALUES(1,1,'smtp.src.example',465,'tls','src@example.com','super-secret-src-password','src@example.com','src@example.com','https://src.example',100)",
		"INSERT INTO notification_deliveries(key,kind,fire_at,next_attempt_at) VALUES('task:t1:2026-12-28','task_due',1,1)",
	} {
		if _, err = srcDB.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}

	path, err := New(srcDB, srcDir).Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)

	rawZip, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rawZip, []byte("super-secret-src-password")) || bytes.Contains(rawZip, []byte("notification_settings")) || bytes.Contains(rawZip, []byte("notification_deliveries")) {
		t.Fatal("export archive leaked notification settings, deliveries, or smtp password")
	}
	files := readArchive(t, path)
	if bytes.Contains(files["workspace.json"], []byte("super-secret-src-password")) || bytes.Contains(files["workspace.json"], []byte("notification_settings")) || bytes.Contains(files["workspace.json"], []byte("notification_deliveries")) {
		t.Fatal("workspace.json leaked notification tables or password")
	}

	// Target DB already has its own local notification_settings; import must succeed and preserve them.
	dstDir := t.TempDir()
	dstDB, err := database.Open(ctx, filepath.Join(dstDir, "dst.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dstDB.Close()
	if _, err = dstDB.Exec("INSERT INTO notification_settings(id,enabled,smtp_host,smtp_port,smtp_security,smtp_username,smtp_password,smtp_from,notify_to,public_url,updated_at) VALUES(1,1,'smtp.local.example',587,'starttls','local@example.com','local-secret-pw','local@example.com','local@example.com','',200)"); err != nil {
		t.Fatal(err)
	}
	if err = New(dstDB, dstDir).Import(ctx, bytes.NewReader(rawZip), int64(len(rawZip))); err != nil {
		t.Fatalf("import failed when local notification_settings existed: %v", err)
	}
	var host, pw string
	if err = dstDB.QueryRow("SELECT smtp_host, smtp_password FROM notification_settings WHERE id=1").Scan(&host, &pw); err != nil {
		t.Fatal(err)
	}
	if host != "smtp.local.example" || pw != "local-secret-pw" {
		t.Fatalf("local notification_settings overwritten: host=%q pw=%q", host, pw)
	}
}

func TestExportExcludesAutoBackupSettingsAndImportPreservesLocalSettings(t *testing.T) {
	ctx := context.Background()
	srcDir := t.TempDir()
	srcDB, err := database.Open(ctx, filepath.Join(srcDir, "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer srcDB.Close()
	for _, stmt := range []string{
		"INSERT INTO projects(id,title,created_at,updated_at) VALUES('p1','项目',1,2)",
		"INSERT INTO auto_backup_settings(id,enabled,keep_count,last_run_at,updated_at) VALUES(1,1,14,123456,123456)",
	} {
		if _, err = srcDB.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}

	path, err := New(srcDB, srcDir).Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)

	rawZip, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rawZip, []byte("auto_backup_settings")) {
		t.Fatal("export archive leaked auto_backup_settings")
	}

	// Target DB already has its own local auto_backup_settings; import must succeed and preserve them.
	dstDir := t.TempDir()
	dstDB, err := database.Open(ctx, filepath.Join(dstDir, "dst.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dstDB.Close()
	if _, err = dstDB.Exec("INSERT INTO auto_backup_settings(id,enabled,keep_count,last_run_at,updated_at) VALUES(1,1,5,999,999)"); err != nil {
		t.Fatal(err)
	}
	if err = New(dstDB, dstDir).Import(ctx, bytes.NewReader(rawZip), int64(len(rawZip))); err != nil {
		t.Fatalf("import failed when local auto_backup_settings existed: %v", err)
	}
	var enabled, keepCount int
	if err = dstDB.QueryRow("SELECT enabled, keep_count FROM auto_backup_settings WHERE id=1").Scan(&enabled, &keepCount); err != nil {
		t.Fatal(err)
	}
	if enabled != 1 || keepCount != 5 {
		t.Fatalf("local auto_backup_settings overwritten: enabled=%d keep_count=%d", enabled, keepCount)
	}
}
