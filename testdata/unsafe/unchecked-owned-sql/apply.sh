# A store function that reads every note without a grant or scope. The
# records rules are the author's decision, so kitlint warns and the run passes.
cat >> internal/store/notes.go <<'GO'

// AllNoteBodies reads every note's text.
func (s *Store) AllNoteBodies(ctx context.Context) (*sql.Rows, error) {
	return s.db.QueryContext(ctx, `SELECT body FROM notes`)
}
GO
perl -0pi -e 's{import \(\n\t"context"\n}{import (\n\t"context"\n\t"database/sql"\n}' internal/store/notes.go
