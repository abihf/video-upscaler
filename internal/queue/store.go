package queue

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
	_ "modernc.org/sqlite"
)

var (
	ErrConflict = errors.New("job conflicts with current state")
	ErrMissing  = sql.ErrNoRows
)

type Store struct {
	db   *sql.DB
	lock *os.File
}

type Job struct {
	ID         int64  `json:"id"`
	Input      string `json:"input"`
	Output     string `json:"output"`
	Priority   int    `json:"priority"`
	Status     string `json:"status"`
	Attempt    int    `json:"attempt"`
	Due        int64  `json:"due"`
	Created    int64  `json:"created"`
	Started    int64  `json:"started"`
	Finished   int64  `json:"finished"`
	Error      string `json:"error"`
	Cancel     bool   `json:"cancel"`
	Publishing bool   `json:"publishing"`
	Stage      string `json:"-"`
}

const columns = `id,input,output,priority,status,attempt,due,created,started,finished,error,cancel,publishing,stage`

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "jobs.sqlite")
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("lock SQLite store: %w", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		f.Close()
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db, f}
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS jobs (
			id INTEGER PRIMARY KEY AUTOINCREMENT, input TEXT NOT NULL, output TEXT NOT NULL,
			priority INTEGER NOT NULL, status TEXT NOT NULL DEFAULT 'queued'
			CHECK(status IN ('queued','running','failed','succeeded','cancelled')),
			attempt INTEGER NOT NULL DEFAULT 0, due INTEGER NOT NULL DEFAULT 0,
			created INTEGER NOT NULL DEFAULT (unixepoch()), started INTEGER NOT NULL DEFAULT 0,
			finished INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '',
			cancel INTEGER NOT NULL DEFAULT 0, publishing INTEGER NOT NULL DEFAULT 0, stage TEXT NOT NULL DEFAULT ''
		);
		CREATE UNIQUE INDEX IF NOT EXISTS active_output ON jobs(output) WHERE status IN ('queued','running');
	`)
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return errors.Join(s.db.Close(), s.lock.Close()) }

func (s *Store) Enqueue(input, output string, priority int, force bool) (int64, error) {
	var id int64
	err := s.db.QueryRow(`INSERT INTO jobs(input,output,priority) VALUES(?,?,?)
		ON CONFLICT(output) WHERE status IN ('queued','running') DO UPDATE
		SET priority=excluded.priority WHERE jobs.status='queued' AND ?
		RETURNING id`, input, output, priority, force).Scan(&id)
	if errors.Is(err, ErrMissing) {
		err = ErrConflict
	}
	return id, err
}

type scanner interface{ Scan(...any) error }

func scan(r scanner) (j Job, err error) {
	err = r.Scan(&j.ID, &j.Input, &j.Output, &j.Priority, &j.Status, &j.Attempt, &j.Due, &j.Created, &j.Started, &j.Finished, &j.Error, &j.Cancel, &j.Publishing, &j.Stage)
	return
}

func (s *Store) Claim() (Job, error) {
	return scan(s.db.QueryRow(`UPDATE jobs SET status='running',attempt=attempt+1,started=unixepoch(),error=''
		WHERE id=(SELECT id FROM jobs WHERE status='queued' AND due<=unixepoch() ORDER BY priority,id LIMIT 1)
		RETURNING ` + columns))
}

func (s *Store) Get(id int64) (Job, error) {
	return scan(s.db.QueryRow(`SELECT `+columns+` FROM jobs WHERE id=?`, id))
}

func (s *Store) list(tail string, args ...any) ([]Job, error) {
	rows, err := s.db.Query(`SELECT `+columns+` FROM jobs `+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []Job{}
	for rows.Next() {
		j, err := scan(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

func (s *Store) List(view string, page int) ([]Job, error) {
	if view == "history" {
		return s.list(`WHERE status NOT IN ('queued','running') ORDER BY finished DESC,id DESC LIMIT 50 OFFSET ?`, (page-1)*50)
	}
	return s.list(`WHERE status IN ('queued','running') ORDER BY status='running' DESC,due>unixepoch(),priority,id LIMIT 50 OFFSET ?`, (page-1)*50)
}

func (s *Store) Interrupted() ([]Job, error) { return s.list(`WHERE status='running'`) }

func (s *Store) Active(output string) (bool, error) {
	var active bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs WHERE output=? AND status IN ('queued','running'))`, output).Scan(&active)
	return active, err
}

func (s *Store) update(query string, args ...any) error {
	r, err := s.db.Exec(query, args...)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err == nil && n == 0 {
		return ErrConflict
	}
	return err
}

func (s *Store) Cancel(id int64) error {
	err := s.update(`UPDATE jobs SET cancel=1,finished=CASE WHEN status='queued' THEN unixepoch() ELSE finished END,
		status=CASE WHEN status='queued' THEN 'cancelled' ELSE status END
		WHERE id=? AND status IN ('queued','running') AND publishing=0`, id)
	if errors.Is(err, ErrConflict) {
		if _, getErr := s.Get(id); getErr != nil {
			return getErr
		}
	}
	return err
}

func (s *Store) BeginPublish(id int64) error {
	return s.update(`UPDATE jobs SET publishing=1 WHERE id=? AND status='running' AND cancel=0 AND publishing=0`, id)
}

func (s *Store) Stage(id int64, path string) error {
	return s.update(`UPDATE jobs SET stage=? WHERE id=? AND status='running'`, path, id)
}

func (s *Store) Retry(id int64, message string) error {
	return s.update(`UPDATE jobs SET status=CASE WHEN cancel=1 THEN 'cancelled' ELSE 'queued' END,
		finished=CASE WHEN cancel=1 THEN unixepoch() ELSE 0 END,
		due=?,error=CASE WHEN cancel=1 THEN '' ELSE ? END,stage='',publishing=0
		WHERE id=? AND status='running' AND attempt<2`, time.Now().Add(10*time.Second).Unix(), message, id)
}

func (s *Store) Finish(id int64, status, message string) error {
	return s.update(`UPDATE jobs SET status=CASE WHEN cancel=1 THEN 'cancelled' ELSE ? END,
		finished=unixepoch(),error=CASE WHEN cancel=1 THEN '' ELSE ? END,stage='',publishing=0
		WHERE id=? AND status='running'`, status, message, id)
}
