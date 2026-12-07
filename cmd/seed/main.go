//go:build perf

// Command seed builds a deterministic dataset for make perf (make seed;
// docs/PERFORMANCE.md, "Seeded data"). It exists only in the perf build.
//
//	go run -tags perf ./cmd/seed -size 10k [-seed 1] [-dir perf/data] [-facts FILE]
//
// It writes perf/data/<size>-<seed>.db and a sidecar <size>-<seed>.json
// naming the plan, the method, the dataset's checksum and a hash of the
// migrations. A cache whose sidecar, migrations or checksum no longer match
// is rebuilt; a good one is reused untouched. Up to 10,000 notes are added
// through the store, as people add them; above that they are written in
// bulk and a sample is read back through the store.
//
// For an app that keeps its records apart for each workspace (tenancy in
// app.yaml), every seeded person acts in the workspace seedTenant, which is
// the one make perf's stand-in for the gateway signs, and the command gives
// itself the settings the store needs to open.
//
// When the app removes the starter's notes, it changes the parts marked
// "The notes" below: what viaStore adds, what bulk writes and reads back,
// and the tables checksum covers.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/uppertoe/vps-app-kit/gateway"
	"github.com/uppertoe/vps-app-kit/seed"
	"github.com/uppertoe/vps-app-kit/sqlitex"

	app "github.com/uppertoe/vps-app-template"
	"github.com/uppertoe/vps-app-template/internal/store"
)

// schema names the sidecar's format.
const schema = "backbar.dataset/1"

// bodyWords is the number of words in each seeded note.
const bodyWords = 12

// seedTenant is the workspace every seeded person acts in, for an app that
// declares tenancy: make perf's stand-in for the gateway signs the same one.
const seedTenant = "tenant-a"

// tenant is seedTenant for an app that declares tenancy, and "" otherwise.
var tenant string

// verifySample is the number of bulk notes read back through the store.
const verifySample = 50

// sidecar is <size>-<seed>.json.
type sidecar struct {
	Schema     string `json:"schema"`
	Name       string `json:"name"`
	Size       int    `json:"size"`
	Seed       uint64 `json:"seed"`
	Method     string `json:"method"`
	Checksum   string `json:"checksum"`
	Migrations string `json:"migrations"`
}

func main() {
	size := flag.String("size", "", "the dataset size: 100, 10k, 100k, 1m or a number of notes")
	seedN := flag.Uint64("seed", 1, "the plan's seed")
	dir := flag.String("dir", "perf/data", "where the dataset is kept")
	facts := flag.String("facts", "", "a make perf facts file to append the dataset's facts to")
	flag.Parse()
	m, err := app.Manifest()
	if err != nil {
		fmt.Fprintln(os.Stderr, "make seed:", err)
		os.Exit(1)
	}
	if m.Tenancy != nil {
		// The store of an app that declares tenancy opens only with the
		// settings a server gives it. The dataset is built offline, so the
		// command sets them for itself.
		tenant = seedTenant
		os.Setenv("GATEWAY_SENDS_TENANT", "true")
		os.Setenv("GATEWAY_ASSERTION", "enforce")
	}
	if err := run(context.Background(), *size, *seedN, *dir, *facts); err != nil {
		fmt.Fprintln(os.Stderr, "make seed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, size string, seedN uint64, dir, factsPath string) error {
	n, err := seed.ParseSize(size)
	if err != nil {
		return err
	}
	name := strings.ToLower(size)
	plan := seed.DefaultPlan(n)
	plan.Seed = seedN
	base := filepath.Join(dir, fmt.Sprintf("%s-%d", name, seedN))
	dbPath, sidePath := base+".db", base+".json"

	migr, err := migrationsHash()
	if err != nil {
		return err
	}
	side, ok := reusable(ctx, dbPath, sidePath, name, plan, migr)
	if ok {
		fmt.Printf("The dataset %s is up to date: %s\n", name, dbPath)
	} else {
		if side, err = build(ctx, dir, dbPath, sidePath, name, plan, migr); err != nil {
			return err
		}
		fmt.Printf("Built the dataset %s (%d notes, %s): %s\n", name, plan.Size, side.Method, dbPath)
	}
	if factsPath != "" {
		f, err := os.OpenFile(factsPath, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
		if err != nil {
			return err
		}
		fmt.Fprintf(f, "dataset=%s\ndataset_size=%d\ndataset_seed=%d\ndataset_method=%s\ndataset_checksum=%s\n",
			side.Name, side.Size, side.Seed, side.Method, side.Checksum)
		if err := f.Close(); err != nil {
			return err
		}
	}
	return nil
}

// migrationsHash is a hash of the app's migration files in name order, so a
// dataset built before a migration changed is rebuilt.
func migrationsHash() (string, error) {
	fsys := store.Migrations()
	var names []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, p)
		}
		return err
	})
	if err != nil {
		return "", err
	}
	sort.Strings(names)
	h := sha256.New()
	var l [8]byte
	for _, p := range names {
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return "", err
		}
		for _, part := range [][]byte{[]byte(p), b} {
			binary.BigEndian.PutUint64(l[:], uint64(len(part)))
			h.Write(l[:])
			h.Write(part)
		}
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// reusable reports whether the cached dataset matches the plan, the
// migrations and its own sidecar. The check reads a copy, so the cache is
// never touched.
func reusable(ctx context.Context, dbPath, sidePath, name string, plan seed.Plan, migr string) (sidecar, bool) {
	var s sidecar
	b, err := os.ReadFile(sidePath)
	if err != nil || json.Unmarshal(b, &s) != nil {
		return s, false
	}
	if s.Schema != schema || s.Name != name || s.Size != plan.Size || s.Seed != plan.Seed || s.Migrations != migr || s.Method != method(plan) {
		return s, false
	}
	tmp, err := os.MkdirTemp("", "seed-check-")
	if err != nil {
		return s, false
	}
	defer os.RemoveAll(tmp)
	cp := filepath.Join(tmp, "check.db")
	if err := copyFile(dbPath, cp); err != nil {
		return s, false
	}
	sum, err := checksum(ctx, cp)
	return s, err == nil && sum == s.Checksum
}

func method(p seed.Plan) string {
	if p.Size <= seed.StoreLimit {
		return "store"
	}
	return "bulk"
}

// build makes the dataset in a temporary file beside the cache and moves it
// into place, then writes the sidecar.
func build(ctx context.Context, dir, dbPath, sidePath, name string, plan seed.Plan, migr string) (sidecar, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return sidecar{}, err
	}
	_ = os.Remove(sidePath)
	tmp, err := os.MkdirTemp(dir, ".build-")
	if err != nil {
		return sidecar{}, err
	}
	defer os.RemoveAll(tmp)
	work := filepath.Join(tmp, "data.db")

	m := method(plan)
	switch m {
	case "store":
		err = viaStore(ctx, work, plan)
	default:
		err = bulk(ctx, work, plan)
	}
	if err != nil {
		return sidecar{}, err
	}
	sum, err := checksum(ctx, work)
	if err != nil {
		return sidecar{}, err
	}
	for _, ext := range []string{"-wal", "-shm"} {
		_ = os.Remove(work + ext)
		_ = os.Remove(dbPath + ext)
	}
	if err := os.Rename(work, dbPath); err != nil {
		return sidecar{}, err
	}
	s := sidecar{Schema: schema, Name: name, Size: plan.Size, Seed: plan.Seed, Method: m, Checksum: sum, Migrations: migr}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return sidecar{}, err
	}
	if err := os.WriteFile(sidePath+".tmp", append(b, '\n'), 0o644); err != nil {
		return sidecar{}, err
	}
	if err := os.Rename(sidePath+".tmp", sidePath); err != nil {
		return sidecar{}, err
	}
	// The cache must pass the same check a later run makes, or it is not
	// complete (for example, a WAL that was not checkpointed into the file).
	if _, ok := reusable(ctx, dbPath, sidePath, name, plan, migr); !ok {
		_ = os.Remove(sidePath)
		return sidecar{}, errors.New("the dataset does not match its own checksum after it was built")
	}
	return s, nil
}

// as is the context of a seeded person, who holds the user role, in the
// seeded workspace when the app declares tenancy.
func as(ctx context.Context, email string) context.Context {
	return gateway.WithIdentity(ctx, gateway.Identity{Email: email, Roles: []string{"user"}, Tenant: tenant})
}

// The notes: viaStore adds each note through the store, as the owner the plan names,
// at the plan's time.
func viaStore(ctx context.Context, path string, plan seed.Plan) error {
	st, err := store.Open(ctx, path)
	if err != nil {
		return err
	}
	var at time.Time
	st.WithClock(func() time.Time { return at })
	err = seed.ViaStore(ctx, plan, func(ctx context.Context, i int) error {
		pctx := as(ctx, plan.Owner(i))
		g, err := st.Records().Create(pctx, "notes")
		if err != nil {
			return err
		}
		at = plan.Time(i)
		_, err = st.AddNote(pctx, g, plan.Text(i, bodyWords))
		return err
	})
	// Closing the last connection checkpoints the WAL into the file and
	// removes it, so the file alone holds the dataset.
	return errors.Join(err, st.Close())
}

// The notes: bulk runs the migrations through the store, writes the notes in bulk, and
// reads a sample back through the store.
func bulk(ctx context.Context, path string, plan seed.Plan) error {
	st, err := store.Open(ctx, path)
	if err != nil {
		return err
	}
	if err := st.Close(); err != nil {
		return err
	}
	db, err := sqlitex.Open(path)
	if err != nil {
		return err
	}
	cols := []string{"body", "created_at"}
	// A notes table kept apart for each workspace holds its rows in the
	// seeded workspace, as the store would store them.
	tenantCol := ""
	if m, err := app.Manifest(); err == nil {
		if rec, ok := m.RecordFor("notes"); ok {
			tenantCol = rec.Tenant
		}
	}
	if tenantCol != "" {
		cols = append(cols, tenantCol)
	}
	err = seed.Bulk(ctx, db, plan, "notes", cols, func(i int) []any {
		row := []any{plan.Text(i, bodyWords), plan.Time(i).UTC().Format(time.RFC3339Nano)}
		if tenantCol != "" {
			row = append(row, tenant)
		}
		return row
	})
	if err := errors.Join(err, db.Close()); err != nil {
		return err
	}

	st, err = store.Open(ctx, path)
	if err != nil {
		return err
	}
	err = seed.Verify(ctx, plan, verifySample, func(ctx context.Context, i int) error {
		pctx := as(ctx, plan.Owner(i))
		scope, err := st.Records().Visible(pctx, "notes")
		if err != nil {
			return err
		}
		n, err := st.Note(pctx, scope, int64(i+1))
		if err != nil {
			return err
		}
		if n.Body != plan.Text(i, bodyWords) || !n.CreatedAt.Equal(plan.Time(i)) {
			return fmt.Errorf("note %d does not read back as written", i+1)
		}
		return nil
	})
	// Closing the last connection checkpoints the WAL into the file and
	// removes it, so the file alone holds the dataset.
	return errors.Join(err, st.Close())
}

// The notes: checksum covers the tables the dataset fills.
func checksum(ctx context.Context, path string) (string, error) {
	db, err := sqlitex.Open(path)
	if err != nil {
		return "", err
	}
	sum, err := seed.Checksum(ctx, db, "notes")
	return sum, errors.Join(err, db.Close())
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
