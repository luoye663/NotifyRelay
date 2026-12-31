package update

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/buildinfo"
)

func TestProgramDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, script, want string
		mode               os.FileMode
	}{
		{"illegal instruction", "#!/bin/sh\nulimit -c 0\nkill -ILL $$\n", "SIGILL", 0700},
		{"permissions", "#!/bin/sh\nexit 0\n", "directory permissions", 0600},
		{"format", "not an executable", "format or architecture", 0700},
		{"mismatch", "#!/bin/sh\necho 'notifyd v2.0.10'\n", "Expected v2.0.1, got v2.0.10", 0700},
		{"bad output", "#!/bin/sh\necho invalid\n", "Invalid version output", 0700},
		{"exit code", "#!/bin/sh\nexit 9\n", "exit status 9", 0700},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "notifyd")
			if err := os.WriteFile(p, []byte(tc.script), tc.mode); err != nil {
				t.Fatal(err)
			}
			if err := checkVersion(t.Context(), p, "v2.0.1"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %s, got %v", tc.want, err)
			}
		})
	}
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if err := checkVersion(ctx, "/bin/true", "v2.0.1"); err == nil || !strings.Contains(err.Error(), "self-check timed out") {
		t.Fatal(err)
	}
}

func TestTimelineDownloadAndRestart(t *testing.T) {
	const current, target = "v1.2.0", "v1.2.2"
	old := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = old })
	t.Setenv(baseEnv, current)
	fixture, _ := signFixture(t, target)
	client := &http.Client{Transport: roundTrip(func(r *http.Request) *http.Response {
		data := fixture[filepath.Base(r.URL.Path)]
		return &http.Response{StatusCode: 200, ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data))}
	})}
	for _, result := range []string{"success", "rolled_back", "failed"} {
		t.Run(result, func(t *testing.T) {
			buildinfo.Version = current
			dir := t.TempDir()
			root := filepath.Join(dir, "updates")
			if err := mkdir(root); err != nil {
				t.Fatal(err)
			}
			stage := filepath.Join(root, "staging")
			m := New(dir)
			ctx, cancel := context.WithCancel(t.Context())
			m.cancel = cancel
			m.status.Progress = Progress{Stage: "verifying", Task: "one", Target: target}
			m.changed()
			m.finishDownload(ctx, stage, m.prepareWithClient(ctx, stage, target, client))
			// 程序重启后要从已验证的暂存包恢复，不能依赖浏览器收到每次进度事件。
			m = New(dir)
			s := m.Status()
			if s.Stage != "ready" || s.Timeline == nil {
				t.Fatalf("did not restore staged update: %+v", s)
			}
			var stages []string
			for _, step := range s.Timeline.Steps {
				if step.At == 0 || step.Result != "success" {
					t.Fatalf("invalid completed step: %+v", step)
				}
				stages = append(stages, step.Stage)
			}
			if !slices.Equal(stages, []string{"verifying", "downloading", "checksum", "extracting", "version_check", "ready"}) {
				t.Fatal(stages)
			}
			if err := m.Action("restart", target, "one", ""); err != nil {
				t.Fatal(err)
			}
			l := launcher{root: root, dir: dir, agent: true}
			j := journal{Active: current}
			if result == "failed" {
				j.Task, j.Target, j.Result, j.Reason = "one", target, "failed", "备份失败"
				if err := save(root, "state.json", j); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := l.prepare(t.Context(), j, ""); err != nil {
					t.Fatal(err)
				}
				j, err := load(root)
				if err != nil {
					t.Fatal(err)
				}
				if result == "rolled_back" {
					if err := l.rollback(t.Context(), j); err != nil {
						t.Fatal(err)
					}
				} else {
					buildinfo.Version = target
					t.Setenv("NOTIFYRELAY_TRIAL", "1")
					trial := New(dir)
					if err := Commit(dir); err != nil {
						t.Fatal(err)
					}
					trial.Committed()
				}
			}
			after := New(dir).Status()
			if after.Timeline == nil || after.Timeline.Task != "one" || len(after.Timeline.Steps) <= len(stages) || !slices.Equal(after.Timeline.Steps[:len(stages)], s.Timeline.Steps) {
				t.Fatalf("lost process history: %+v", after.Timeline)
			}
			steps := after.Timeline.Steps
			last := steps[len(steps)-1]
			if result == "failed" {
				if after.Stage != "ready" || last.Stage != "restarting" || last.Result != "failed" || last.Error != j.Reason {
					t.Fatal(after, steps)
				}
			} else if after.Stage != result || last.Stage != result || len(steps) != len(stages)+2 {
				t.Fatal(after, steps)
			}
		})
	}
}

func TestTimelineFailureCancelAndRetry(t *testing.T) {
	const current, target = "v1.0.0", "v1.0.1"
	old := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = old })
	buildinfo.Version = current
	t.Setenv(baseEnv, current)
	signFixture(t, target)
	dir := t.TempDir()
	root := filepath.Join(dir, "updates")
	if err := mkdir(root); err != nil {
		t.Fatal(err)
	}
	m := New(dir)
	m.status.Progress = Progress{Stage: "verifying", Task: "first", Target: target}
	m.changed()
	m.progress("downloading", 0, 200, 0)
	snapshot := m.Status()
	m.progress("downloading", 100, 200, 50)
	if m.Status().Timeline != snapshot.Timeline {
		t.Fatal("byte progress rewrote timeline")
	}
	m.progress("checksum", 200, 200, 0)
	m.status.Stage, m.status.Error = "failed", "安装包 SHA-256 校验失败"
	m.changed()
	if snapshot.Timeline.Steps[1].Result != "running" {
		t.Fatal("mutated previously published snapshot")
	}
	m = New(dir)
	failed := m.Status()
	if failed.Stage != "failed" || failed.Timeline == nil || len(failed.Timeline.Steps) != 3 {
		t.Fatal(failed)
	}
	last := failed.Timeline.Steps[2]
	if last.Stage != "checksum" || last.Result != "failed" || last.Error != failed.Error {
		t.Fatal(last)
	}
	m.status.Progress = Progress{Stage: "verifying", Task: "retry", Target: target}
	m.changed()
	m.progress("downloading", 0, 200, 0)
	ctx, cancel := context.WithCancel(t.Context())
	m.cancel = cancel
	if err := m.Action("cancel", target, "retry", ""); err != nil {
		t.Fatal(err)
	}
	m.finishDownload(ctx, filepath.Join(root, "staging"), ctx.Err())
	cancelled := New(dir).Status()
	if cancelled.Stage != "idle" || cancelled.Timeline == nil || cancelled.Timeline.Task != "retry" || len(cancelled.Timeline.Steps) != 2 || cancelled.Timeline.Steps[1].Result != "cancelled" {
		t.Fatal(cancelled, cancelled.Timeline)
	}
}
