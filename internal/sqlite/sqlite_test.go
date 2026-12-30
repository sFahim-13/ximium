package sqlite

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The databases are written by Python's sqlite3, i.e. by SQLite itself, and
// the same query is answered by both sides.
const gen = `
import sqlite3,sys,json,random,os
path,ps,mode,seed=sys.argv[1],int(sys.argv[2]),sys.argv[3],int(sys.argv[4])
random.seed(seed)
c=sqlite3.connect(path,isolation_level=None)
c.execute('pragma page_size=%d'%ps)
c.execute('pragma journal_mode=%s'%mode)
if mode=='wal': c.execute('pragma wal_autocheckpoint=%d'%random.choice([0,5,1000]))
c.execute('''create table "wf" ("id" varchar(36) primary key not null, "name" varchar(128), "active" boolean, "nodes" text default ('a,b(c)'), [odd name] real, "updatedAt" datetime(3) not null default (strftime('%Y','now')), constraint "x" check ("active" in (0,1)))''')
c.execute('create table n(id integer primary key autoincrement, v, big)')
words=['é✓','नमस्ते','plain','"q"',"it's"]
for i in range(random.randint(1,900)):
    c.execute('insert into wf values(?,?,?,?,?,?)',('k%d'%i,random.choice(words)*random.randint(0,9),i%2,'z'*random.choice([0,1,50,ps-40,ps,ps*3+7,40]),random.random()*1e6,'2026-%d'%i))
for i in range(random.randint(1,600)):
    c.execute('insert into n(v,big) values(?,?)',(random.choice([0,1,-1,127,-128,32767,-32768,8388607,-8388608,2**31-1,-2**31,2**47-1,-2**47,2**63-1,-2**63,None,1.5]),None))
c.execute('begin'); c.execute('delete from wf where rowid%7=3'); c.execute('update wf set name=name||\'!\' where rowid%5=1'); c.execute('commit')
c.execute('alter table wf add column added text')
c.execute("insert into wf(id,name,active,added) values('last','last one',1,'yes')")
c.execute('begin'); c.execute("insert into n(v) values('uncommitted')")
out={'wf':c.execute('select id,name,active,"odd name",updatedAt,length(nodes),added from wf order by rowid').fetchall(),'n':c.execute("select id,v from n where v is not 'uncommitted' order by rowid").fetchall()}
json.dump(out,open(path+'.json','w'))
sys.stdout.flush()
os._exit(0)
`

func TestAgainstSQLite(t *testing.T) {
	t.Parallel()
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	dir := t.TempDir()
	seed := 0
	for _, ps := range []int{512, 1024, 4096, 65536} {
		for _, mode := range []string{"delete", "wal"} {
			for k := 0; k < 4; k++ {
				seed++
				p := filepath.Join(dir, fmt.Sprintf("%d-%s-%d.db", ps, mode, k))
				if out, err := exec.Command(py, "-I", "-c", gen, p, fmt.Sprint(ps), mode, fmt.Sprint(seed)).CombinedOutput(); err != nil {
					t.Fatalf("%v %s", err, out)
				}
				var want struct{ Wf, N [][]any }
				b, _ := os.ReadFile(p + ".json")
				if err := json.Unmarshal(b, &want); err != nil {
					t.Fatal(err)
				}
				db, err := Open(p)
				if err != nil {
					t.Fatal(err)
				}
				i := 0
				err = db.Rows("wf", []string{"id", "name", "active", "odd name", "updatedAt", "nodes", "added", "nope"}, func(_ int64, r []any) bool {
					n := -1
					if s, ok := r[5].(string); ok {
						n = len([]rune(s))
					}
					got := fmt.Sprint(r[0], "|", r[1], "|", r[2], "|", r[4], "|", n, "|", r[6], r[7])
					w := want.Wf[i]
					wn := -1
					if f, ok := w[5].(float64); ok {
						wn = int(f)
					}
					exp := fmt.Sprint(w[0], "|", w[1], "|", w[2], "|", w[4], "|", wn, "|", w[6], nil)
					// Defaults of a column that was added later are not applied.
					if got != exp {
						t.Fatalf("%s row %d\n got %s\nwant %s", p, i, got, exp)
					}
					i++
					return true
				})
				if err != nil || i != len(want.Wf) {
					t.Fatalf("%s: %d of %d rows, %v", p, i, len(want.Wf), err)
				}
				i = 0
				err = db.Rows("n", []string{"id", "v"}, func(_ int64, r []any) bool {
					w := want.N[i]
					if fmt.Sprint(r[0]) != fmt.Sprint(w[0]) {
						t.Fatalf("rowid alias: %v %v", r, w)
					}
					var a, b float64
					switch v := r[1].(type) {
					case int64:
						a = float64(v)
					case float64:
						a = v
					}
					b, _ = w[1].(float64)
					if a != b {
						t.Fatalf("number: %v %v", r, w)
					}
					i++
					return true
				})
				if err != nil || i != len(want.N) {
					t.Fatalf("%s: n: %d of %d rows, %v", p, i, len(want.N), err)
				}
				db.Close()
			}
		}
	}
}

func TestDamagedFilesDoNotPanic(t *testing.T) {
	t.Parallel()
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	p := filepath.Join(t.TempDir(), "a.db")
	if err := exec.Command(py, "-I", "-c", gen, p, "1024", "wal", "3").Run(); err != nil {
		t.Fatal(err)
	}
	orig, _ := os.ReadFile(p)
	for i := 0; i < 1200; i++ {
		b := append([]byte(nil), orig...)
		for k := 0; k < 4; k++ {
			b[(i*7919+k*104729)%len(b)] ^= byte(1 << (i % 8))
		}
		if i%10 == 0 {
			b = b[:len(b)*(i%97)/97]
		}
		q := p + ".x"
		os.WriteFile(q, b, 0o600)
		db, err := Open(q)
		if err != nil {
			continue
		}
		n := 0
		_ = db.Rows("wf", []string{"id", "name", "updatedAt"}, func(int64, []any) bool { n++; return n < 5000 })
		db.Close()
	}
}
