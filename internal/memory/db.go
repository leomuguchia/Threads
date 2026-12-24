package memory

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"
	"unicode"

	_ "github.com/mattn/go-sqlite3"
)

const schema = `
CREATE TABLE IF NOT EXISTS tasks(pos INTEGER PRIMARY KEY, id TEXT, role TEXT, done INTEGER, data TEXT);
CREATE TABLE IF NOT EXISTS score(n INTEGER PRIMARY KEY, data TEXT);
CREATE TABLE IF NOT EXISTS spend(n INTEGER PRIMARY KEY, at INTEGER, who TEXT, tokens INTEGER);
CREATE TABLE IF NOT EXISTS events(n INTEGER PRIMARY KEY, task TEXT, err INTEGER, line TEXT);
CREATE INDEX IF NOT EXISTS events_task ON events(task, n);
CREATE VIRTUAL TABLE IF NOT EXISTS events_fts USING fts5(line, content='events', content_rowid='n');
CREATE TABLE IF NOT EXISTS meta(k TEXT PRIMARY KEY, v INTEGER);
CREATE TABLE IF NOT EXISTS map(path TEXT PRIMARY KEY, stamp TEXT, job TEXT);
`

// open returns the database, creating it on first use. The caller holds s.mu.
func (s *Store) open() (*sql.DB, error) {
	if s.db != nil {
		return s.db, nil
	}
	if err := os.MkdirAll(s.Path(""), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", "file:"+strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(s.Path("threads.db"))+"?_busy_timeout=5000&_synchronous=1")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	s.db = db
	return db, nil
}

func (s *Store) tx(f func(*sql.Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.open()
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) lines(query string, args ...any) (out []string, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		rows, err := tx.Query(query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var l string
			if err := rows.Scan(&l); err != nil {
				return err
			}
			out = append(out, l)
		}
		return rows.Err()
	})
	return out, err
}

type Row struct {
	ID, Role string
	Done     bool
	Data     string
}

func (s *Store) SaveTasks(rows []Row) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM tasks"); err != nil {
			return err
		}
		for i, r := range rows {
			if _, err := tx.Exec("INSERT INTO tasks VALUES(?,?,?,?,?)", i, r.ID, r.Role, r.Done, r.Data); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) Tasks() ([]string, error) { return s.lines("SELECT data FROM tasks ORDER BY pos") }

func (s *Store) AddScore(data string) error {
	return s.tx(func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO score(data) VALUES(?)", data)
		return err
	})
}

func (s *Store) Scores() ([]string, error) { return s.lines("SELECT data FROM score ORDER BY n") }

type Spend struct {
	At     time.Time
	Who    string
	Tokens int
}

func (s *Store) AddSpend(x Spend) error {
	return s.tx(func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO spend(at,who,tokens) VALUES(?,?,?)", x.At.UnixNano(), x.Who, x.Tokens)
		return err
	})
}

// RetireSpends keeps old spend in the rolling windows but frees every task budget.
func (s *Store) RetireSpends() error {
	return s.tx(func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE spend SET who=''")
		return err
	})
}

func (s *Store) Spends() (out []Spend, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		rows, err := tx.Query("SELECT at,who,tokens FROM spend ORDER BY n")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var at int64
			var x Spend
			if err := rows.Scan(&at, &x.Who, &x.Tokens); err != nil {
				return err
			}
			x.At = time.Unix(0, at)
			out = append(out, x)
		}
		return rows.Err()
	})
	return out, err
}

// index reads log lines written since the last call. log.jsonl is the truth, the tables can be rebuilt.
func (s *Store) index() error {
	return s.tx(func(tx *sql.Tx) error {
		var off int64
		if err := tx.QueryRow("SELECT v FROM meta WHERE k='log'").Scan(&off); err != nil && err != sql.ErrNoRows {
			return err
		}
		f, err := os.Open(s.Path("log.jsonl"))
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if info.Size() < off { // the log was replaced, start over
			off = 0
			if _, err := tx.Exec("DELETE FROM events; INSERT INTO events_fts(events_fts) VALUES('delete-all')"); err != nil {
				return err
			}
		}
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			return err
		}
		data, err := io.ReadAll(f)
		if err != nil {
			return err
		}
		end := bytes.LastIndexByte(data, '\n') + 1
		if end == 0 {
			return nil
		}
		add, err := tx.Prepare("INSERT INTO events(task,err,line) VALUES(?,?,?)")
		if err != nil {
			return err
		}
		fts, err := tx.Prepare("INSERT INTO events_fts(rowid,line) VALUES(?,?)")
		if err != nil {
			return err
		}
		for _, l := range strings.Split(string(data[:end]), "\n") {
			var e struct{ Task, Text string }
			if json.Unmarshal([]byte(l), &e) != nil {
				continue
			}
			r, err := add.Exec(e.Task, strings.Contains(e.Text, "=> ERROR: "), l)
			if err != nil {
				return err
			}
			n, err := r.LastInsertId()
			if err != nil {
				return err
			}
			if _, err := fts.Exec(n, l); err != nil {
				return err
			}
		}
		_, err = tx.Exec("INSERT OR REPLACE INTO meta VALUES('log',?)", off+int64(end))
		return err
	})
}

// Search ranks log lines by BM25.
func (s *Store) Search(query string, n int) []string {
	words := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	seen, terms := map[string]bool{}, []string{}
	for _, w := range words {
		if !seen[w] && len(terms) < 24 {
			seen[w], terms = true, append(terms, `"`+w+`"`)
		}
	}
	if len(terms) == 0 || s.index() != nil {
		return nil
	}
	out, _ := s.lines("SELECT line FROM events_fts WHERE events_fts MATCH ? ORDER BY rank LIMIT ?", strings.Join(terms, " OR "), n)
	return out
}

// Recent returns a task's last actions, or only its errors, oldest first.
func (s *Store) Recent(task string, errorsOnly bool, n int) []string {
	if s.index() != nil {
		return nil
	}
	min := 0
	if errorsOnly {
		min = 1
	}
	out, _ := s.lines("SELECT line FROM (SELECT n,line FROM events WHERE task=? AND err>=? ORDER BY n DESC LIMIT ?) ORDER BY n", task, min, n)
	return out
}

// Job returns the cached map entry for a file.
func (s *Store) Job(path, stamp string) (job string, ok bool) {
	err := s.tx(func(tx *sql.Tx) error {
		return tx.QueryRow("SELECT job FROM map WHERE path=? AND stamp=?", path, stamp).Scan(&job)
	})
	return job, err == nil
}

func (s *Store) SetJob(path, stamp, job string) error {
	return s.tx(func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT OR REPLACE INTO map VALUES(?,?,?)", path, stamp, job)
		return err
	})
}
