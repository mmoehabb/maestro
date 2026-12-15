package store

import (
	"context"
	"fmt"
)

// Projects lists every registered, visible project, oldest first.
func (s *Store) Projects(ctx context.Context) ([]Project, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, root, remote, default_branch, no_worktree FROM projects WHERE hidden = 0 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	projects := []Project{}
	for rows.Next() {
		var p Project
		if err := rows.Scan(&p.ID, &p.Root, &p.Remote, &p.DefaultBranch, &p.NoWorktree); err != nil {
			return nil, err
		}
		projects = append(projects, p)
	}
	return projects, rows.Err()
}

// HideProject removes a project from listings without touching its tasks,
// sessions or history; EnsureProject unhides it when re-added.
func (s *Store) HideProject(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET hidden = 1 WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %d not found", id)
	}
	return nil
}
