package roles

import "testing"

func TestMemoryEditorConflictAndUndo(t *testing.T) {
	e := testEnv(t)
	e.MemoryDir = t.TempDir()
	ctx := t.Context()
	m := e.NewMemoryEditor()
	change := func(action, id, text string, rev int64) {
		t.Helper()
		if _, err := m.Apply(ctx, action, id, text, rev); err != nil {
			t.Fatal(err)
		}
	}
	change("save", "", "first", 0)
	rows, err := e.MemoryEntries(ctx, "")
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	r := rows[0]
	change("edit", r.ID, "second", r.Revision)
	if _, err := m.Apply(ctx, "delete", r.ID, "", r.Revision); err == nil {
		t.Fatal("stale delete")
	}
	change("undo", "", "", 0)
	rows, err = e.MemoryEntries(ctx, "")
	if err != nil || len(rows) != 1 || rows[0].Text != "first" {
		t.Fatal(rows, err)
	}
	change("delete", r.ID, "", rows[0].Revision)
	change("undo", "", "", 0)
	rows, err = e.MemoryEntries(ctx, "")
	if err != nil || len(rows) != 1 || rows[0].Text != "first" {
		t.Fatal(rows, err)
	}
}
