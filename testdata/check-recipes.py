"""Prove that every code block in docs/RECIPES.md compiles.

It copies the template to a temporary folder, applies every recipe at once
(files, routes, the migrations, the schedule, the declared records and their
access-matrix rows), stubs any handler a route line names but no recipe
defines, then vets and tests the result and checks that the routes and the
records page still generate. With --mutate it also runs kitmutate, which
requires the matrix to catch a missing check on every declared table. Run
from the repository root:

    python3 testdata/check-recipes.py [--mutate]
"""

import os
import re
import shutil
import subprocess
import sys
import tempfile

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def run(cmd, cwd, env=None):
    r = subprocess.run(cmd, cwd=cwd, env=env, capture_output=True, text=True)
    if r.returncode != 0:
        print(f"FAIL {' '.join(cmd)}\n{r.stdout}\n{r.stderr}")
        sys.exit(1)
    return r.stdout


def main():
    work = tempfile.mkdtemp(prefix="recipes-")
    app = os.path.join(work, "app")
    # Only the top-level data/ and testdata/ are left out: brand/testdata
    # and internal/web/testdata hold the version 1 goldens that the
    # packages' own tests read.
    top = os.path.abspath(ROOT)
    def ignore(d, names):
        skip = {".git"}
        if os.path.abspath(d) == top:
            skip |= {"data", "testdata"}
        return [n for n in names if n in skip]
    shutil.copytree(ROOT, app, ignore=ignore)
    md = open(os.path.join(app, "docs", "RECIPES.md")).read()
    blocks = re.findall(r"```(\w+)\n(.*?)```", md, re.S)
    # The empty-record errors read exactly as the owner approved them.
    for sentence in ("The draft is empty. Write something before saving it.",
                     "The comment is empty. Write something before adding it."):
        if f'Sentence("{sentence}")' not in md:
            print(f"FAIL docs/RECIPES.md no longer gives the approved error {sentence!r}")
            sys.exit(1)
    go = [b for lang, b in blocks if lang == "go"]
    web = os.path.join(app, "internal", "web")

    def write(rel, body, mode="w"):
        with open(os.path.join(app, rel), mode) as f:
            f.write(body)

    n_files = 0
    for b in go:
        if b.startswith("package "):
            pkg = b.split()[1]
            n_files += 1
            # A block that registers matrix tests, or holds a test, is a
            # test file.
            suffix = "_test.go" if "testkit." in b or "\nfunc Test" in b else ".go"
            write(os.path.join("internal", pkg, f"recipe{n_files}{suffix}"), b)
        elif b.lstrip().startswith("// ") and "func (s *Store)" in b:
            write(os.path.join("internal", "store", "notes.go"), "\n" + b, "a")
        elif b.startswith("var ") and "ownership.Unrestricted(" in b:
            # notes.go already imports the ownership package.
            write(os.path.join("internal", "store", "notes.go"), "\n" + b, "a")
    n_sql = 1
    for lang, b in blocks:
        if lang == "sql":
            n_sql += 1
            write(os.path.join("internal", "store", "migrations", f"{n_sql:04d}_recipe.sql"), b)
        if lang == "html":
            # A template that names its file in a first-line comment is
            # written there; any other is the rota page.
            m = re.match(r"\{\{/\* internal/web/templates/([a-z_]+\.html) \*/\}\}", b)
            write(os.path.join("internal", "web", "templates", m.group(1) if m else "rota.html"), b)

    # A recipe that declares records adds them to app.yaml, and its matrix
    # rows to design-docs/access-matrix.md, as an author would.
    for lang, b in blocks:
        if lang == "yaml" and b.startswith("records:\n"):
            y_path = os.path.join(app, "app.yaml")
            y = open(y_path).read()
            if "\nrecords:\n" not in y:
                print("FAIL app.yaml no longer has the records list the drafts recipe adds to")
                sys.exit(1)
            y = y.replace("\nrecords:\n", "\nrecords:\n" + b[len("records:\n"):], 1)
            open(y_path, "w").write(y)
        if lang == "markdown" and b.startswith("| "):
            m_path = os.path.join(app, "design-docs", "access-matrix.md")
            lines = open(m_path).read().split("\n")
            last = max(i for i, l in enumerate(lines) if re.match(r"^\| .*`[a-z0-9._-]+` \|", l))
            lines[last + 1:last + 1] = b.rstrip("\n").split("\n")
            open(m_path, "w").write("\n".join(lines))

    # A recipe that declares roles adds them to app.yaml, as an author would,
    # so that the routes naming them still generate.
    for lang, b in blocks:
        if lang == "yaml" and b.startswith("roles:\n"):
            y_path = os.path.join(app, "app.yaml")
            y = open(y_path).read()
            if "\nroles:\n" not in y:
                print("FAIL app.yaml no longer has the roles list the role recipe adds to")
                sys.exit(1)
            y = y.replace("\nroles:\n", "\nroles:\n" + b[len("roles:\n"):], 1)
            open(y_path, "w").write(y)

    srv_path = os.path.join(web, "server.go")
    srv = open(srv_path).read()
    route_lines = [l.strip() for b in go for l in b.splitlines() if l.strip().startswith("rt.")]
    srv = srv.replace("\treturn rt\n}", "\t" + "\n\t".join(route_lines) + "\n\n\treturn rt\n}")
    if "github *webhook.Endpoint" not in srv and any("s.github" in l for l in route_lines):
        srv = re.sub(r"(type Server struct \{.*?)\n\}", r"\1\n\tgithub *webhook.Endpoint\n}", srv, count=1, flags=re.S)
        srv = srv.replace("import (\n", 'import (\n\t"github.com/uppertoe/vps-app-kit/webhook"\n', 1)
        build = [b for b in go if b.lstrip().startswith("if d.Store != nil")][0]
        srv = srv.replace("\treturn s, nil\n}", build + "\treturn s, nil\n}", 1)
        srv = srv.replace("import (\n", 'import (\n\t"context"\n', 1)
    existing = "".join(open(os.path.join(web, f)).read() for f in os.listdir(web) if f.endswith(".go"))
    existing += srv
    for name in sorted(set(re.findall(r"\bs\.(\w+)\)?\s*$", "\n".join(route_lines), re.M))):
        is_field = re.search(r"type Server struct \{[^}]*\n\t" + name + r"\s", srv) is not None
        if f"func (s *Server) {name}(" not in existing and not is_field:
            srv += f"\nfunc (s *Server) {name}(w http.ResponseWriter, r *http.Request) {{}}\n"
    open(srv_path, "w").write(srv)

    main_path = os.path.join(app, "cmd", "server", "main.go")
    mn = open(main_path).read()
    sched = [b for b in go if "st.Lease(" in b.split("\n", 1)[0]]
    if sched:
        anchor = "\tlc.Started()\n"
        if anchor not in mn:
            print("FAIL main.go no longer has the lc.Started() the schedule recipe goes before")
            sys.exit(1)
        mn = mn.replace(anchor, sched[0] + anchor)
        open(main_path, "w").write(mn)

    env = dict(os.environ, GITHUB_WEBHOOK_SECRET="x" * 40)
    run(["gofmt", "-w", "."], app)
    run(["go", "vet", "./..."], app, env)
    run(["go", "test", "-tags", "kittest", "./..."], app, env)
    routes = run(["go", "run", "./cmd/server", "-routes"], app, env)
    run(["go", "run", "./cmd/server", "-caddy"], app, env)
    records = run(["go", "run", "./cmd/server", "-records"], app, env)
    if "(`drafts`)" not in records or "counts every draft" not in records:
        print("FAIL the records page does not list the drafts recipe's table and its Unrestricted reason")
        sys.exit(1)
    print(f"ok: {len(go)} Go blocks from docs/RECIPES.md compile, test and generate; {routes.count(chr(10))} routes")
    mutate_reservations(app, env)
    if "--mutate" in sys.argv:
        # The recipes' access matrix must catch a missing check on every
        # declared table. The run tests the app once per table, so the
        # self-test runs it weekly rather than on every push.
        out = run(["go", "run", "github.com/uppertoe/vps-app-kit/cmd/kitmutate", "-pkg", "./internal/...", "-run", "^TestAccessMatrix$", "."], app, env)
        print(out, end="")
        if "caught   drafts" not in out:
            print("FAIL kitmutate did not report the drafts table as caught")
            sys.exit(1)
    shutil.rmtree(work)


def mutate_reservations(app, env):
    """The bookings recipe's tests must catch each safeguard's removal.

    Removing the trigger must fail the test that writes past the store, and
    removing the check in Reserve as well must let two overlapping bookings
    through, which the concurrency test must catch.
    """
    mig = [f for f in os.listdir(os.path.join(app, "internal", "store", "migrations"))
           if "reservations_no_overlap" in open(os.path.join(app, "internal", "store", "migrations", f)).read()]
    store = [f for f in os.listdir(os.path.join(app, "internal", "store"))
             if f.endswith(".go") and "func (s *Store) Reserve(" in open(os.path.join(app, "internal", "store", f)).read()]
    if len(mig) != 1 or len(store) != 1:
        print("FAIL the bookings recipe's migration or its Reserve function was not found")
        sys.exit(1)
    mig_path = os.path.join(app, "internal", "store", "migrations", mig[0])
    store_path = os.path.join(app, "internal", "store", store[0])
    sql, go = open(mig_path).read(), open(store_path).read()

    def must_fail(what, pkg, test):
        r = subprocess.run(["go", "test", "-tags", "kittest", "-count=1", "-run", f"^{test}$", pkg], cwd=app, env=env, capture_output=True, text=True)
        if r.returncode == 0:
            print(f"FAIL with {what}, {test} still passed")
            sys.exit(1)
        if f"--- FAIL: {test}" not in r.stdout:
            print(f"FAIL with {what}, {test} did not run to a failure:\n{r.stdout}\n{r.stderr}")
            sys.exit(1)

    no_trigger = re.sub(r"CREATE TRIGGER reservations_no_overlap.*?END;", "", sql, flags=re.S)
    no_check = re.sub(r"if clash \{\s*return ErrOverlap\s*\}", "_ = clash", go)
    if no_trigger == sql or no_check == go:
        print("FAIL the bookings recipe's trigger or its check in Reserve could not be removed")
        sys.exit(1)
    # A fresh database for each run, since the migration's text changes.
    open(mig_path, "w").write(no_trigger)
    must_fail("the trigger removed", "./internal/store/", "TestDatabaseRefusesAnOverlap")
    open(store_path, "w").write(no_check)
    must_fail("the trigger and the check removed", "./internal/web/", "TestSimultaneousOverlappingReservations")
    open(mig_path, "w").write(sql)
    open(store_path, "w").write(go)
    print("ok: removing the trigger, then the check, fails the bookings recipe's tests")


if __name__ == "__main__":
    main()
