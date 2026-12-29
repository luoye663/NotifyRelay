package update

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"
)

type Timeline struct {
	Task   string `json:"task_id"`
	Target string `json:"target_version"`
	Steps  []Step `json:"steps"`
}

type Step struct {
	Stage  string `json:"stage"`
	At     int64  `json:"at"`
	Result string `json:"result"`
	Error  string `json:"error,omitempty"`
}

const (
	timelineFile = "timeline.json"
	// 同一个暂存包允许多次尝试重启，限制历史大小以适应节点状态帧。
	maxSteps = 32
)

// 每次只在阶段变化时复制和落盘，下载字节数仍由 Progress 实时上报。
// 已交给 HTTP 和节点连接的快照可能正在编码，不能原地修改其中的步骤。
func (m *Manager) recordStep() {
	s := &m.status
	t := s.Timeline
	// 取消后任务回到 idle，此时沿用刚结束的任务标识。
	if t == nil || s.Task != "" && s.Task != t.Task {
		if s.Task == "" {
			return
		}
		t = &Timeline{Task: s.Task, Target: s.Target}
	}
	var last Step
	if n := len(t.Steps); n != 0 {
		last = t.Steps[n-1]
	}
	if s.Stage == last.Stage && s.Error == last.Error {
		return
	}
	steps := slices.Clone(t.Steps)
	next := Step{Stage: s.Stage, At: time.Now().UnixMilli(), Result: "running", Error: s.Error}
	switch {
	case s.Stage == "idle":
		next.Stage, next.Result = "cancelled", "cancelled"
	case s.Stage == "rolled_back":
		next.Result = "rolled_back"
	case s.Error != "" || s.Stage == "failed":
		next.Stage, next.Result = "failed", "failed"
	case s.Stage == "ready" || s.Stage == "success":
		next.Result = "success"
	}
	if last.Result == "running" {
		switch next.Result {
		case "failed", "cancelled":
			// 将失败原因留在实际出错的阶段，避免把失败的自检标成成功。
			next.Stage, next.At = last.Stage, last.At
			steps = steps[:len(steps)-1]
		case "rolled_back":
			steps[len(steps)-1].Result = "failed"
		default:
			steps[len(steps)-1].Result = "success"
		}
	}
	steps = append(steps, next)
	if len(steps) > maxSteps {
		steps = steps[len(steps)-maxSteps:]
	}
	s.Timeline = &Timeline{Task: t.Task, Target: t.Target, Steps: steps}
	if err := save(m.dir, timelineFile, s.Timeline); err != nil {
		slog.Warn("save update timeline", "error", err)
	}
}

// 过程记录只用于展示。就绪、试运行和切换结果必须来自已校验的暂存包与启动器日志。
func (m *Manager) restoreTimeline() {
	path := filepath.Join(m.dir, timelineFile)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<10 {
		return
	}
	raw, err := os.ReadFile(path)
	var t Timeline
	if err != nil || json.Unmarshal(raw, &t) != nil || !Stable(t.Target) || t.Task == "" ||
		len(t.Task) > 128 || len(t.Steps) == 0 || len(t.Steps) > maxSteps {
		return
	}
	s := &m.status
	last := t.Steps[len(t.Steps)-1]
	if t.Task == s.Task && t.Target == s.Target && last.Result != "cancelled" {
		s.Timeline = &t
		// 重启准备失败后可以再次尝试。状态仍是 ready，保留上一次失败的步骤。
		if last.Error == s.Error && last.Result == "failed" && s.Error != "" {
			return
		}
		m.recordStep()
		return
	}
	// 下载失败或取消时启动器仍保留上一次切换结果。恢复本次记录，不能覆盖有效暂存包。
	if s.Stage == "ready" || s.Stage == "restarting" || !Newer(t.Target, s.Current) {
		return
	}
	switch last.Result {
	case "cancelled":
		s.Progress = Progress{Stage: "idle"}
	case "failed", "running":
		s.Progress = Progress{Task: t.Task, Target: t.Target, Stage: "failed", Error: last.Error}
		if last.Result == "running" {
			s.Error = "Service restart interrupted the update. Download again"
		}
	default:
		return
	}
	s.Timeline = &t
	if last.Result == "running" {
		m.recordStep()
	}
}
