package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"

	"ximium/internal/scan"
	"ximium/internal/shell"
	"ximium/internal/sqlite"
	"ximium/internal/tasks"
)

// Workflow is one n8n workflow.
type Workflow struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Active  bool   `json:"active"`
	Updated int64  `json:"updated"`
}

func (a *App) n8nFolder() string {
	base := a.Sys.Env("N8N_USER_FOLDER")
	if base == "" {
		base = a.Sys.Home
	}
	return filepath.Join(base, ".n8n")
}

// workflows reads n8n's own database, so it works whether or not n8n runs.
func (a *App) workflows() ([]Workflow, error) {
	if t := a.Sys.Env("DB_TYPE"); t != "" && t != "sqlite" {
		return nil, errors.New("this n8n keeps its workflows in a database server")
	}
	db, err := sqlite.Open(filepath.Join(a.n8nFolder(), "database.sqlite"))
	if errors.Is(err, os.ErrNotExist) {
		return []Workflow{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer db.Close()
	out := []Workflow{}
	str := func(v any) string { s, _ := v.(string); return s }
	yes := func(v any) bool { n, _ := v.(int64); return n == 1 }
	err = db.Rows("workflow_entity", []string{"id", "name", "active", "activeVersionId", "isArchived", "updatedAt"}, func(_ int64, r []any) bool {
		if yes(r[4]) {
			return true
		}
		w := Workflow{ID: str(r[0]), Name: str(r[1]), Active: yes(r[2]) || str(r[3]) != ""}
		if w.ID == "" {
			if n, ok := r[0].(int64); ok { // very old databases count
				w.ID = itoa(n)
			}
		}
		if t, err := time.Parse("2006-01-02 15:04:05.999", str(r[5])); err == nil {
			w.Updated = t.Unix()
		}
		out = append(out, w)
		return true
	})
	if errors.Is(err, sqlite.ErrNoTable) {
		return out, nil
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Active != out[j].Active {
			return out[i].Active
		}
		return out[i].Updated > out[j].Updated
	})
	return out, err
}

func itoa(n int64) string {
	if n < 0 {
		return ""
	}
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

// backupN8n has n8n write every workflow to its own file.
func (a *App) backupN8n(it *scan.Item) (tasks.Task, error) {
	if it.Tool != "n8n" || it.Source == "container" {
		return tasks.Task{}, errors.New("only n8n installed on this PC can be backed up")
	}
	spec, err := a.startSpec(it, true)
	if err != nil {
		return tasks.Task{}, err
	}
	return a.Tasks.Add(tasks.Spec{Kind: "backup", Title: "n8n workflows", Item: it.ID, Tool: "n8n", Lane: "files", Run: func(ctx context.Context, r *tasks.Run) error {
		docs := sysDocuments(a.Sys.Home)
		dir := filepath.Join(docs, "Ximium backups", "n8n "+time.Now().Format("2006-01-02 15.04"))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		r.Step("Saving workflows to %s", dir)
		// The same program and script as a start, with another command.
		args := []string{spec.Args[0], "export:workflow", "--backup", "--output=" + dir}
		if err := r.Exec(ctx, jobOf(spec, args), nil); err != nil {
			_ = os.Remove(dir)
			return err
		}
		files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		if len(files) == 0 {
			_ = os.Remove(dir)
			return errors.New("n8n has no workflows to save")
		}
		r.Note("Passwords and keys are not in these files; n8n keeps them separately.", nil)
		return shell.Reveal(dir)
	}}), nil
}
