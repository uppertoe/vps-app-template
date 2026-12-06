# A table whose rows name the person who added them, not declared under
# records. kitlint warns and the run passes.
cat > internal/store/migrations/0002_votes.sql <<'SQL'
CREATE TABLE votes (
    id          INTEGER PRIMARY KEY,
    voter_email TEXT NOT NULL
);
SQL
