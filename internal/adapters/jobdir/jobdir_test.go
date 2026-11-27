package jobdir_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobkey"
	"github.com/NexuraGrid/nxgans/internal/domain"
)

func TestNewIDSortsByTimeAndNamesAKey(t *testing.T) {
	a := jobdir.NewID(time.Date(2026, 11, 27, 13, 0, 0, 0, time.FixedZone("X", -5*3600)))
	b := jobdir.NewID(time.Date(2026, 11, 27, 18, 0, 1, 0, time.UTC))
	if !strings.HasPrefix(a, "20261127T180000Z-") || len(a) != len("20261127T180000Z-")+6 {
		t.Fatalf("id %q is not UTC", a)
	}
	if !(a < b) || !jobdir.IsID(a) || !jobdir.IsID(b) {
		t.Fatalf("%q, %q", a, b)
	}
	if id, err := jobkey.ID("/var/lib/nxgans/jobs/" + a); err != nil || id != a {
		t.Fatalf("the key of %q: %q %v", a, id, err)
	}
	if jobdir.NewID(time.Now()) == jobdir.NewID(time.Now()) {
		t.Fatal("two IDs of the same second are equal")
	}
}

func TestIsIDRefusesOtherNames(t *testing.T) {
	for _, n := range []string{"lock", ".lock.guard", "lock.tmp", "20261127T180000Z", "20261127T180000Z-ABCDEF", "x20261127T180000Z-abcdef", "20261127T180000Z-abcdef/.."} {
		if jobdir.IsID(n) {
			t.Errorf("%q", n)
		}
	}
}

func TestRoots(t *testing.T) {
	if r := jobdir.LinuxRoot(true, "/home/ana"); r != "/var/lib/nxgans/jobs" {
		t.Fatal(r)
	}
	if r := jobdir.LinuxRoot(false, "/home/ana"); r != "/home/ana/.local/state/nxgans/jobs" {
		t.Fatal(r)
	}
}

func TestFinishWritesTheReportAndTheEnd(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "20261127T130000Z-abc123")
	os.Mkdir(dir, 0o700)
	start := time.Date(2026, 11, 27, 13, 0, 0, 0, time.UTC)
	launched := jobdir.Status{ID: "20261127T130000Z-abc123", Host: "web1", State: jobdir.Running, Started: start}
	data, _ := json.Marshal(launched)
	os.WriteFile(filepath.Join(dir, jobdir.StatusFile), data, 0o600)

	j, err := jobdir.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Start("web1", "v1.6.0", start.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	report := []jobdir.Entry{
		jobdir.EntryOf(domain.ResourceReport{Resource: "user[a]", Changes: []domain.Change{{Summary: "create user", Commands: []string{"useradd hunter2"}, Uploads: []domain.Upload{{Path: "/x", Content: []byte("hunter2")}}}}, Applied: true}),
		jobdir.EntryOf(domain.ResourceReport{Resource: "group[g]"}),
		jobdir.EntryOf(domain.ResourceReport{Resource: "file[/f]", Err: errors.New("file[/f]: broken")}),
	}
	end := start.Add(5 * time.Minute)
	if err := j.Finish(jobdir.Failed, "", report, end); err != nil {
		t.Fatal(err)
	}

	var got jobdir.Status
	data, _ = os.ReadFile(filepath.Join(dir, jobdir.StatusFile))
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.State != jobdir.Failed || got.Version != "v1.6.0" || !got.Started.Equal(start) || got.Finished == nil || !got.Finished.Equal(end) || got.Changed != 1 || got.Same != 1 || got.Failures != 1 {
		t.Fatalf("status %+v", got)
	}
	rep, _ := os.ReadFile(filepath.Join(dir, jobdir.ReportFile))
	if strings.Contains(string(rep), "hunter2") || !strings.Contains(string(rep), `"create user"`) || !strings.Contains(string(rep), `"file[/f]: broken"`) {
		t.Fatalf("report %s", rep)
	}
	for _, f := range []string{jobdir.StatusFile, jobdir.ReportFile} {
		if info, _ := os.Stat(filepath.Join(dir, f)); info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %04o", f, info.Mode().Perm())
		}
	}
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{jobdir.ReportFile, jobdir.StatusFile}) {
		t.Fatalf("left behind: %v", names)
	}
}

func TestStartWithoutALaunchedStatusSetsTheStart(t *testing.T) {
	dir := t.TempDir()
	j, err := jobdir.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 27, 13, 0, 0, 0, time.UTC)
	j.Start("web1", "v1", now)
	var got jobdir.Status
	data, _ := os.ReadFile(filepath.Join(dir, jobdir.StatusFile))
	json.Unmarshal(data, &got)
	if got.State != jobdir.Running || !got.Started.Equal(now) || got.Finished != nil || got.ID != filepath.Base(dir) {
		t.Fatalf("%+v", got)
	}
}

func TestOpenReadsAStatusOfALaterVersion(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, jobdir.StatusFile), []byte(`{"id":"x","state":"running","hooks":[{"name":"a"}]}`), 0o600)
	j, err := jobdir.Open(dir)
	if err != nil || j.Status.State != jobdir.Running {
		t.Fatalf("%+v %v", j, err)
	}
}

func TestEffectiveState(t *testing.T) {
	s := jobdir.Status{State: jobdir.Running}
	if s.Effective(true) != jobdir.Running || s.Effective(false) != jobdir.Interrupted {
		t.Fatal(s)
	}
	s.State = jobdir.Succeeded
	if s.Effective(false) != jobdir.Succeeded {
		t.Fatal(s)
	}
}
