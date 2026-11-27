//go:build lab

// Lab tests: real systemd, sshd and nxgans runner in a disposable container
// with KillUserProcesses=yes. Run them with testdata/lab/run.sh.
package launcher_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/become"
	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/launcher"
	"github.com/NexuraGrid/nxgans/internal/adapters/ssh"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

const labRunner = "/opt/nxgans-lab/nxgans"

func labEnv(t *testing.T, name string) string {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		t.Skip(name + " is not set (run testdata/lab/run.sh)")
	}
	return v
}

// dial connects to the lab as user; with become, commands run as root
// through sudo with the password "lab".
func dial(t *testing.T, user string, withBecome bool) ports.Transport {
	t.Helper()
	port, err := strconv.Atoi(labEnv(t, "NXGANS_LAB_PORT"))
	must(t, err)
	st, err := ssh.Dial(ctx, ssh.Config{Address: "127.0.0.1", Port: port, User: user,
		KeyFile: labEnv(t, "NXGANS_LAB_KEY"), KnownHostsFile: labEnv(t, "NXGANS_LAB_KNOWN_HOSTS")})
	must(t, err)
	if !withBecome {
		return st
	}
	s := become.Sudo{Inner: st, Password: "lab"}
	must(t, s.Verify(ctx))
	return s
}

// inLab runs script as root inside the lab container, outside any SSH
// session, to look at what a job left.
func inLab(t *testing.T, script string) string {
	t.Helper()
	argv := append(strings.Fields(labEnv(t, "NXGANS_LAB_SH")), "sh", "-c", script)
	out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return strings.TrimSpace(string(out))
}

// installRunner uploads the nxgans binary built for the lab, once.
func installRunner(t *testing.T) {
	t.Helper()
	bin, err := os.ReadFile(labEnv(t, "NXGANS_LAB_RUNNER"))
	must(t, err)
	tr := dial(t, "admin", true)
	defer tr.Close()
	out, err := tr.RunInput(ctx, "mkdir -p /opt/nxgans-lab && cat > "+labRunner+".tmp && chmod 0755 "+labRunner+".tmp && mv -f "+labRunner+".tmp "+labRunner, bin)
	must(t, err)
	if out.ExitCode != 0 {
		t.Fatal(out.Stderr)
	}
}

// waitEnd waits for the job in dir to leave running and returns its status.
func waitEnd(t *testing.T, dir string, limit time.Duration) jobdir.Status {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		raw := inLab(t, "cat "+dir+"/status.json 2>/dev/null || true")
		var st jobdir.Status
		if raw != "" && json.Unmarshal([]byte(raw), &st) == nil && st.State != jobdir.Running {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s still not finished: %s", dir, raw)
		}
		time.Sleep(time.Second)
	}
}

// dump is the log and the report of the job in dir, for failure messages.
func dump(t *testing.T, dir string) string {
	t.Helper()
	return inLab(t, "cat "+dir+"/log "+dir+"/report.json 2>&1; journalctl -q --no-pager -n 20 2>/dev/null | grep -i nxgans; true")
}

func labJob(timeout time.Duration, run string) bundle.Bundle {
	return bundle.Bundle{Version: "lab", Host: "lab", OS: "linux", Timeout: timeout, Resources: []ports.Resource{
		modules.Command{Name: "work", Run: run, Always: true},
	}}
}

// assertCleanedUp checks a finished job left no key, no sealed bundle, no
// lock and no unit, and that the secret is nowhere in its state.
func assertCleanedUp(t *testing.T, j launcher.Job, keyPath, root, unitScope string) {
	t.Helper()
	if got := inLab(t, "ls "+keyPath+" "+j.Dir+"/"+bundle.SealedFile+" "+root+"/lock 2>/dev/null; true"); got != "" {
		t.Fatalf("left behind: %s", got)
	}
	if got := inLab(t, unitScope+" show -p LoadState --value "+j.Unit); got != "not-found" {
		t.Fatalf("unit %s is %s", j.Unit, got)
	}
	if got := inLab(t, "grep -rl "+secret+" "+j.Dir+" || true"); got != "" {
		t.Fatalf("the secret is in %s", got)
	}
	// The key went through stdin: not on any command line sudo or systemd logged.
	if n := inLab(t, "journalctl -q --no-pager | grep -c AGE-SECRET-KEY || true"); n != "0" {
		t.Fatalf("the job key is in the journal %s time(s)", n)
	}
}

// A root job (become, password used at launch only) runs as a system unit,
// survives the end of the SSH session that launched it, and cleans up.
func TestLabRootJobOutlivesItsSession(t *testing.T) {
	installRunner(t)
	inLab(t, "rm -f /var/tmp/lab/root.*")
	tr := dial(t, "admin", true)
	tg, err := launcher.Probe(ctx, tr, "lab", true)
	must(t, err)
	j, err := launcher.Launch(ctx, tr, tg, labRunner, labJob(time.Hour,
		"sleep 15; id -u > /var/tmp/lab/root.uid; printf '%s' \"$HOME\" > /var/tmp/lab/root.home; : "+secret), time.Now())
	must(t, err)

	// One job per host: a second launch is refused while the first runs.
	_, err = launcher.Launch(ctx, tr, tg, labRunner, labJob(time.Hour, "true"), time.Now())
	if err == nil || err.Error() != "lab: job "+j.ID+" is running (nxgans jobs status)" {
		t.Fatalf("second launch: %v", err)
	}
	must(t, tr.Close()) // the operator goes away; logind kills the session's processes
	// The job must outlive the session: wait until logind has ended it.
	if n := inLab(t, "for i in $(seq 20); do n=$(loginctl list-sessions --no-legend | grep -c admin); [ \"$n\" = 0 ] && break; sleep 1; done; echo $n"); n != "0" {
		t.Fatalf("%s admin sessions left", n)
	}
	if st := inLab(t, "systemctl show -p ActiveState --value "+j.Unit); st != "active" {
		t.Fatalf("after the session ended the unit is %s", st)
	}

	st := waitEnd(t, j.Dir, 90*time.Second)
	if st.State != jobdir.Succeeded || st.Changed != 1 {
		t.Fatalf("status %+v\n%s", st, dump(t, j.Dir))
	}
	if uid := inLab(t, "cat /var/tmp/lab/root.uid"); uid != "0" {
		t.Fatalf("ran as uid %s", uid)
	}
	if home := inLab(t, "cat /var/tmp/lab/root.home"); home != "/root" {
		t.Fatalf("HOME = %q", home)
	}
	if mode := inLab(t, "stat -c %a "+tg.JobsRoot()+" "+j.Dir); mode != "700\n700" {
		t.Fatalf("modes %q", mode)
	}
	assertCleanedUp(t, j, "/run/nxgans/jobs/"+j.ID+".key", tg.JobsRoot(), "systemctl")
}

// A rootless job runs as a user unit of a lingering user and survives the
// end of its session too.
func TestLabRootlessJobOutlivesItsSession(t *testing.T) {
	installRunner(t)
	tr := dial(t, "lingered", false)
	tg, err := launcher.Probe(ctx, tr, "lab", false)
	must(t, err)
	j, err := launcher.Launch(ctx, tr, tg, labRunner, labJob(time.Hour, "sleep 15; id -un > \"$HOME/lab.user\"; : "+secret), time.Now())
	must(t, err)
	must(t, tr.Close())

	st := waitEnd(t, j.Dir, 90*time.Second)
	if st.State != jobdir.Succeeded {
		t.Fatalf("status %+v\n%s", st, dump(t, j.Dir))
	}
	if u := inLab(t, "cat /home/lingered/lab.user"); u != "lingered" {
		t.Fatalf("ran as %q", u)
	}
	if owner := inLab(t, "stat -c %U "+j.Dir); owner != "lingered" {
		t.Fatalf("job directory owned by %s", owner)
	}
	assertCleanedUp(t, j, tg.RuntimeDir+"/nxgans/jobs/"+j.ID+".key", tg.JobsRoot(),
		"systemctl --user -M lingered@")
}

// Without linger the host is refused, and nothing is written.
func TestLabRootlessWithoutLingerIsRefused(t *testing.T) {
	tr := dial(t, "plain", false)
	defer tr.Close()
	_, err := launcher.Probe(ctx, tr, "lab", false)
	if err == nil || err.Error() != `service mode needs linger for plain on lab: ask an administrator to run "loginctl enable-linger plain"` {
		t.Fatalf("err = %v", err)
	}
	if got := inLab(t, "ls -A /home/plain/.local 2>/dev/null; true"); got != "" {
		t.Fatalf("written: %s", got)
	}
}

// The job's own time limit ends it as timeout, before systemd's backstop.
func TestLabJobRunsOutOfTime(t *testing.T) {
	installRunner(t)
	tr := dial(t, "admin", true)
	defer tr.Close()
	tg, err := launcher.Probe(ctx, tr, "lab", true)
	must(t, err)
	j, err := launcher.Launch(ctx, tr, tg, labRunner, labJob(5*time.Second, "sleep 60"), time.Now())
	must(t, err)
	st := waitEnd(t, j.Dir, 60*time.Second)
	if st.State != jobdir.Timeout || st.Reason != "the time limit of 5s ran out" {
		t.Fatalf("status %+v\n%s", st, dump(t, j.Dir))
	}
	assertCleanedUp(t, j, "/run/nxgans/jobs/"+j.ID+".key", tg.JobsRoot(), "systemctl")
}

// The real CLI: apply --detach sends its own binary over SSH, launches the
// job and exits; the job applies the state on the host after the CLI is
// gone. A second launch reuses the binary.
func TestLabApplyDetach(t *testing.T) {
	bin := labEnv(t, "NXGANS_LAB_RUNNER")
	dir := t.TempDir()
	inv := dir + "/inventory.yaml"
	state := dir + "/state.yaml"
	must(t, os.WriteFile(inv, []byte("hosts:\n"+
		"  - name: lab-root\n    address: 127.0.0.1\n    port: "+labEnv(t, "NXGANS_LAB_PORT")+"\n    user: admin\n    become: true\n"+
		"    key: "+labEnv(t, "NXGANS_LAB_KEY")+"\n    known_hosts: "+labEnv(t, "NXGANS_LAB_KNOWN_HOSTS")+"\n"+
		"  - name: lab-user\n    address: 127.0.0.1\n    port: "+labEnv(t, "NXGANS_LAB_PORT")+"\n    user: lingered\n"+
		"    key: "+labEnv(t, "NXGANS_LAB_KEY")+"\n    known_hosts: "+labEnv(t, "NXGANS_LAB_KNOWN_HOSTS")+"\n"), 0o600))
	must(t, os.WriteFile(state, []byte("commands:\n  - name: mark\n    run: sleep 8; id -un > /var/tmp/lab/detach.$(id -un)\n    always: true\n"), 0o600))
	inLab(t, "rm -f /var/tmp/lab/detach.*")

	launch := func() map[string]string {
		cmd := exec.Command(bin, "apply", "--detach", "-i", inv, "-s", state, "--parallel", "2")
		cmd.Env = append(os.Environ(), "NXGANS_BECOME_PASS=lab")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("apply --detach: %v\n%s", err, out)
		}
		ids := map[string]string{}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			f := strings.Fields(line)
			if len(f) < 4 || f[1] != "job" || f[3] != "launched;" {
				t.Fatalf("unexpected line %q\n%s", line, out)
			}
			ids[strings.TrimSuffix(f[0], ":")] = f[2]
		}
		if len(ids) != 2 {
			t.Fatalf("launched %v\n%s", ids, out)
		}
		return ids
	}
	wait := func(ids map[string]string) {
		for host, root := range map[string]string{"lab-root": "/var/lib/nxgans/jobs", "lab-user": "/home/lingered/.local/state/nxgans/jobs"} {
			if st := waitEnd(t, root+"/"+ids[host], 90*time.Second); st.State != jobdir.Succeeded {
				t.Fatalf("%s: %+v\n%s", host, st, dump(t, root+"/"+ids[host]))
			}
		}
	}

	plain := func(args ...string) (string, int) {
		cmd := exec.Command(bin, append([]string{"apply", "-i", inv, "-s", state, "--host", "lab-root"}, args...)...)
		cmd.Env = append(os.Environ(), "NXGANS_BECOME_PASS=lab")
		out, _ := cmd.CombinedOutput()
		return string(out), cmd.ProcessState.ExitCode()
	}

	ids := launch()
	// A plain apply leaves the host to its running job.
	if out, code := plain(); code != 1 || !strings.Contains(out, "  ! lab-root: job "+ids["lab-root"]+" is running (nxgans jobs status)") {
		t.Fatalf("plain apply during the job: exit %d\n%s", code, out)
	}
	wait(ids)
	// Once it ended, a plain apply runs as always.
	if out, code := plain(); code != 0 || !strings.Contains(out, "lab-root: 1 change(s) applied") {
		t.Fatalf("plain apply after the job: exit %d\n%s", code, out)
	}
	if got := inLab(t, "cat /var/tmp/lab/detach.root /var/tmp/lab/detach.lingered"); got != "root\nlingered" {
		t.Fatalf("ran as %q", got)
	}
	if got := inLab(t, "ls /var/lib/nxgans/bin /home/lingered/.local/lib/nxgans/bin; stat -c %U:%a /var/lib/nxgans/bin/lab/nxgans /home/lingered/.local/lib/nxgans/bin/lab/nxgans"); got != "/home/lingered/.local/lib/nxgans/bin:\nlab\n\n/var/lib/nxgans/bin:\nlab\nroot:755\nlingered:755" {
		t.Fatalf("binaries:\n%s", got)
	}
	before := inLab(t, "stat -c %Y /var/lib/nxgans/bin/lab/nxgans")
	time.Sleep(1100 * time.Millisecond)
	wait(launch())
	if after := inLab(t, "stat -c %Y /var/lib/nxgans/bin/lab/nxgans"); after != before {
		t.Fatal("the runner binary was sent again although it had not changed")
	}
}
