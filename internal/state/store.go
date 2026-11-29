package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/engine"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/fsutil"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/workflow"
)

const (
	historyLimit   = 100
	queueLimit     = 50
	processedLimit = 20_000
	logLimit       = 500
)

var (
	workflowNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	idPattern           = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// WorkflowFile is one user workflow document on disk.
type WorkflowFile struct {
	Name     string
	Workflow workflow.Workflow
	Err      error
}

// Store owns one state directory.
type Store struct {
	dir string
}

// New creates the state layout under dir.
func New(dir string) (*Store, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	for _, sub := range []string{"", "runs", "workflow-runs", "workflows"} {
		if err := os.MkdirAll(filepath.Join(abs, sub), 0o700); err != nil {
			return nil, fmt.Errorf("create state directory: %w", err)
		}
	}
	return &Store{dir: abs}, nil
}

// DefaultDir returns the per-user state directory.
func DefaultDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ffbatch"), nil
}

// Dir returns the state directory.
func (s *Store) Dir() string { return s.dir }

// StatePath returns the state.json path.
func (s *Store) StatePath() string { return filepath.Join(s.dir, "state.json") }

// Load reads state.json. Warnings describe non-fatal corruption; a newer
// schema is a hard error so this build never overwrites another version's data.
func (s *Store) Load() (Snapshot, []string, error) {
	data, err := os.ReadFile(s.StatePath())
	if errors.Is(err, os.ErrNotExist) {
		return Snapshot{Schema: Schema}, nil, nil
	}
	if err != nil {
		return Snapshot{Schema: Schema}, nil, fmt.Errorf("read state: %w", err)
	}
	var snapshot Snapshot
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), &snapshot); err != nil {
		corrupt := filepath.Join(s.dir, fmt.Sprintf("state.corrupt-%d.json", time.Now().Unix()))
		if renameErr := os.Rename(s.StatePath(), corrupt); renameErr != nil {
			return Snapshot{Schema: Schema}, nil, fmt.Errorf("quarantine corrupt state: %w", renameErr)
		}
		return Snapshot{Schema: Schema}, []string{"state.json was corrupt and was moved to " + filepath.Base(corrupt)}, nil
	}
	if snapshot.Schema > Schema {
		return Snapshot{}, nil, ErrNewerSchema
	}
	if snapshot.Schema == 0 {
		snapshot.Schema = Schema
	}
	return snapshot, nil, nil
}

// Save writes state.json atomically after applying the store caps.
func (s *Store) Save(snapshot Snapshot) error {
	snapshot = trimSnapshot(snapshot)
	snapshot.Schema = Schema
	snapshot.SavedAt = time.Now()
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fsutil.WriteFile(s.StatePath(), data, 0o600)
}

// SaveRun writes one batch snapshot.
func (s *Store) SaveRun(run *engine.RunSnapshot) error {
	if run == nil {
		return errors.New("run is nil")
	}
	if err := validID(run.ID); err != nil {
		return fmt.Errorf("run id: %w", err)
	}
	copy := *run
	if len(copy.Log) > logLimit {
		copy.Log = append([]engine.LogEntry(nil), copy.Log[len(copy.Log)-logLimit:]...)
	}
	if err := writeJSON(filepath.Join(s.dir, "runs", run.ID+".json"), copy, 0o600); err != nil {
		return err
	}
	pruneJSONDir(filepath.Join(s.dir, "runs"), historyLimit)
	return nil
}

// LoadRuns reads every run snapshot, skipping corrupt files with a warning.
func (s *Store) LoadRuns() ([]*engine.RunSnapshot, []string, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, "runs"))
	if err != nil {
		return nil, nil, err
	}
	var runs []*engine.RunSnapshot
	var warnings []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(s.dir, "runs", entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			warnings = append(warnings, "run "+entry.Name()+": "+err.Error())
			continue
		}
		var run engine.RunSnapshot
		if err := json.Unmarshal(data, &run); err != nil {
			warnings = append(warnings, "run "+entry.Name()+": "+err.Error())
			continue
		}
		runs = append(runs, &run)
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].StartedAt.After(runs[j].StartedAt) })
	return runs, warnings, nil
}

// SaveWorkflowRun writes one workflow snapshot.
func (s *Store) SaveWorkflowRun(run *WorkflowRun) error {
	if run == nil {
		return errors.New("workflow run is nil")
	}
	if err := validID(run.ID); err != nil {
		return fmt.Errorf("workflow run id: %w", err)
	}
	copy := *run
	if len(copy.Log) > logLimit {
		copy.Log = append([]engine.LogEntry(nil), copy.Log[len(copy.Log)-logLimit:]...)
	}
	if err := writeJSON(filepath.Join(s.dir, "workflow-runs", run.ID+".json"), copy, 0o600); err != nil {
		return err
	}
	pruneJSONDir(filepath.Join(s.dir, "workflow-runs"), historyLimit)
	return nil
}

// LoadWorkflowRuns reads every workflow snapshot, skipping corrupt files.
func (s *Store) LoadWorkflowRuns() ([]*WorkflowRun, []string, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, "workflow-runs"))
	if err != nil {
		return nil, nil, err
	}
	var runs []*WorkflowRun
	var warnings []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.dir, "workflow-runs", entry.Name()))
		if err != nil {
			warnings = append(warnings, "workflow "+entry.Name()+": "+err.Error())
			continue
		}
		var run WorkflowRun
		if err := json.Unmarshal(data, &run); err != nil {
			warnings = append(warnings, "workflow "+entry.Name()+": "+err.Error())
			continue
		}
		runs = append(runs, &run)
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].StartedAt.After(runs[j].StartedAt) })
	return runs, warnings, nil
}

// ListWorkflows reads every user workflow document.
func (s *Store) ListWorkflows() ([]WorkflowFile, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, "workflows"))
	if err != nil {
		return nil, err
	}
	files := make([]WorkflowFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".json")
		wf, err := workflow.Load(filepath.Join(s.dir, "workflows", entry.Name()))
		files = append(files, WorkflowFile{Name: name, Workflow: wf, Err: err})
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return files, nil
}

// ReadWorkflow loads one user workflow document and its raw bytes.
func (s *Store) ReadWorkflow(name string) (workflow.Workflow, []byte, error) {
	if err := validWorkflowName(name); err != nil {
		return workflow.Workflow{}, nil, err
	}
	data, err := os.ReadFile(filepath.Join(s.dir, "workflows", name+".json"))
	if err != nil {
		return workflow.Workflow{}, nil, err
	}
	wf, err := workflow.Parse(data)
	return wf, data, err
}

// SaveWorkflow validates and writes a user workflow document atomically.
func (s *Store) SaveWorkflow(name string, data []byte) (workflow.Workflow, error) {
	if err := validWorkflowName(name); err != nil {
		return workflow.Workflow{}, err
	}
	wf, err := workflow.Parse(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}))
	if err != nil {
		return workflow.Workflow{}, err
	}
	if wf.Name != name {
		return workflow.Workflow{}, fmt.Errorf("workflow name %q must match the file name %q", wf.Name, name)
	}
	if err := fsutil.WriteFile(filepath.Join(s.dir, "workflows", name+".json"), data, 0o644); err != nil {
		return workflow.Workflow{}, err
	}
	return wf, nil
}

// DeleteWorkflow removes a user workflow document.
func (s *Store) DeleteWorkflow(name string) error {
	if err := validWorkflowName(name); err != nil {
		return err
	}
	return os.Remove(filepath.Join(s.dir, "workflows", name+".json"))
}

func trimSnapshot(snapshot Snapshot) Snapshot {
	if len(snapshot.History) > historyLimit {
		snapshot.History = append([]WorkItem(nil), snapshot.History[:historyLimit]...)
	}
	if len(snapshot.Queue) > queueLimit {
		snapshot.Queue = append([]WorkItem(nil), snapshot.Queue[:queueLimit]...)
	}
	if len(snapshot.Processed) > processedLimit {
		snapshot.Processed = append([]LedgerEntry(nil), snapshot.Processed[len(snapshot.Processed)-processedLimit:]...)
	}
	return snapshot
}

func pruneJSONDir(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type file struct {
		name string
		mod  time.Time
	}
	files := make([]file, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		files = append(files, file{name: entry.Name(), mod: info.ModTime()})
	}
	if len(files) <= keep {
		return
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	for _, item := range files[:len(files)-keep] {
		_ = os.Remove(filepath.Join(dir, item.name))
	}
}

func writeJSON(path string, value any, perm os.FileMode) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fsutil.WriteFile(path, data, perm)
}

func validID(id string) error {
	if id == "" || !idPattern.MatchString(id) {
		return fmt.Errorf("invalid id %q", id)
	}
	return nil
}

func validWorkflowName(name string) error {
	if !workflowNamePattern.MatchString(name) {
		return fmt.Errorf("invalid workflow name %q", name)
	}
	return nil
}
