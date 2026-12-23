// Package host is everything that runs on the machine that manages the others.
package host

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure Go, keeps cross-compiling simple

	"boxherd/internal/core"
)

// Project is a registered directory on a machine.
type Project struct {
	Name  string   `json:"name"`
	Path  string   `json:"path"`
	Allow []string `json:"allow"`
}

// Machine is a paired client.
type Machine struct {
	ID             string              `json:"id"` // fingerprint of its SSH host key
	Alias          string              `json:"alias"`
	Addr           string              `json:"addr"`
	Port           int                 `json:"port"`
	User           string              `json:"user"`
	OS             string              `json:"os"`
	Arch           string              `json:"arch"`
	Exe            string              `json:"-"`
	HostKey        string              `json:"-"`
	Description    string              `json:"description"`
	Tags           []string            `json:"tags"`
	Projects       []Project           `json:"projects"`
	LastSeen       time.Time           `json:"last_seen,omitzero"`
	Report         *core.MachineStatus `json:"report,omitempty"`
	LatencyMS      int                 `json:"latency_ms,omitempty"` // of the last SSH connect
	PendingRemoval bool                `json:"pending_removal"`
	Status         string              `json:"status"` // ready, working, attention, offline
	Problem        string              `json:"problem,omitempty"`
}

// JobRef is the host's index entry for a job.
type JobRef struct {
	Name      string    `json:"name"`
	MachineID string    `json:"-"`
	Machine   string    `json:"machine"`
	Project   string    `json:"project,omitempty"`
	Prompt    string    `json:"prompt"`
	State     string    `json:"state"` // last state seen
	Updated   time.Time `json:"updated"`
}

// Store is the SQLite registry.
type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS machines(id TEXT PRIMARY KEY, alias TEXT UNIQUE NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS jobs(name TEXT PRIMARY KEY, machine TEXT NOT NULL, project TEXT NOT NULL,
  prompt TEXT NOT NULL, state TEXT NOT NULL, updated INTEGER NOT NULL);`

// machineData is how a machine is stored; it includes the fields hidden from JSON output.
type machineData struct {
	Machine
	StoredExe     string `json:"exe"`
	StoredHostKey string `json:"host_key"`
}

// OpenStore opens the registry.
func OpenStore() (*Store, error) {
	if err := os.MkdirAll(core.Home(), 0o700); err != nil {
		return nil, err
	}
	path := core.Path("registry.db")
	// Transactions take the write lock at once, so a read followed by a write
	// cannot lose another process's change.
	db, err := sql.Open("sqlite", path+"?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("registry: %w", err)
	}
	_ = os.Chmod(path, 0o600)
	return &Store{db}, nil
}

// Close closes the registry.
func (s *Store) Close() error { return s.db.Close() }

// Put inserts or updates a machine.
func (s *Store) Put(m *Machine) error {
	b, err := encodeMachine(m)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO machines(id, alias, data) VALUES(?,?,?)
		ON CONFLICT(id) DO UPDATE SET alias=excluded.alias, data=excluded.data`, m.ID, m.Alias, b)
	return err
}

// Update changes a machine that is still registered, leaving everything change
// does not touch as it is now. A machine removed meanwhile stays removed.
func (s *Store) Update(id string, change func(*Machine)) (err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // does nothing after a commit
	var b []byte
	if err := tx.QueryRow(`SELECT data FROM machines WHERE id=?`, id).Scan(&b); errors.Is(err, sql.ErrNoRows) {
		return core.E("machine_gone")
	} else if err != nil {
		return err
	}
	m, err := decodeMachine(b)
	if err != nil {
		return err
	}
	change(m)
	if b, err = encodeMachine(m); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE machines SET alias=?, data=? WHERE id=?`, m.Alias, b, id); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return core.E("alias_taken", "name", m.Alias)
		}
		return err
	}
	return tx.Commit()
}

func encodeMachine(m *Machine) ([]byte, error) {
	return json.Marshal(machineData{Machine: *m, StoredExe: m.Exe, StoredHostKey: m.HostKey})
}

func decodeMachine(b []byte) (*Machine, error) {
	var d machineData
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	m := d.Machine
	m.Exe, m.HostKey = d.StoredExe, d.StoredHostKey
	if m.Tags == nil {
		m.Tags = []string{}
	}
	if m.Projects == nil {
		m.Projects = []Project{}
	}
	return &m, nil
}

// Machines lists all machines by alias.
func (s *Store) Machines() ([]*Machine, error) {
	rows, err := s.db.Query(`SELECT data FROM machines ORDER BY alias`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Machine{}
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		m, err := decodeMachine(b)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Machine finds one machine by alias. It never guesses.
func (s *Store) Machine(alias string) (*Machine, error) {
	all, err := s.Machines()
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, m := range all {
		if m.Alias == alias {
			return m, nil
		}
		names = append(names, m.Alias)
	}
	return nil, core.E("unknown_machine", "name", alias, "valid", strings.Join(names, ", "))
}

// Delete forgets a machine and its job index.
func (s *Store) Delete(id string) error {
	if _, err := s.db.Exec(`DELETE FROM jobs WHERE machine=?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM machines WHERE id=?`, id)
	return err
}

// AddJob reserves a job name.
func (s *Store) AddJob(j JobRef) error {
	_, err := s.db.Exec(`INSERT INTO jobs VALUES(?,?,?,?,?,?)`, j.Name, j.MachineID, j.Project, j.Prompt, j.State, time.Now().Unix())
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return core.E("job_exists", "name", j.Name)
	}
	return err
}

// SetJobState records the last state seen.
func (s *Store) SetJobState(name, state string) error {
	_, err := s.db.Exec(`UPDATE jobs SET state=?, updated=? WHERE name=? AND state<>?`, state, time.Now().Unix(), name, state)
	return err
}

// startGrace outlasts any call that starts a job. Until then a machine may not
// know a job that is on its way to it.
const startGrace = 2 * time.Minute

// MarkLost records that a machine does not know a job, unless the job is so new
// that it may still be starting. It reports whether the job is now lost.
func (s *Store) MarkLost(name string) (bool, error) {
	res, err := s.db.Exec(`UPDATE jobs SET state=?, updated=? WHERE name=? AND state=? AND updated<=?`,
		core.Lost, time.Now().Unix(), name, core.Running, time.Now().Add(-startGrace).Unix())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteJob drops a job that never started.
func (s *Store) DeleteJob(name string) error {
	_, err := s.db.Exec(`DELETE FROM jobs WHERE name=?`, name)
	return err
}

// Jobs lists jobs, newest first.
func (s *Store) Jobs() ([]JobRef, error) {
	rows, err := s.db.Query(`SELECT j.name, j.machine, m.alias, j.project, j.prompt, j.state, j.updated
		FROM jobs j JOIN machines m ON m.id=j.machine ORDER BY j.updated DESC, j.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []JobRef{}
	for rows.Next() {
		var j JobRef
		var at int64
		if err := rows.Scan(&j.Name, &j.MachineID, &j.Machine, &j.Project, &j.Prompt, &j.State, &at); err != nil {
			return nil, err
		}
		j.Updated = time.Unix(at, 0).UTC()
		out = append(out, j)
	}
	return out, rows.Err()
}

// Job finds one job by name.
func (s *Store) Job(name string) (JobRef, error) {
	all, err := s.Jobs()
	if err != nil {
		return JobRef{}, err
	}
	names := []string{}
	for _, j := range all {
		if j.Name == name {
			return j, nil
		}
		names = append(names, j.Name)
	}
	sort.Strings(names)
	return JobRef{}, core.E("unknown_job", "name", name, "valid", strings.Join(names, ", "))
}
