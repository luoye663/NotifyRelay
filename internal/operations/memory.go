package operations

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
)

type IngestMemory struct {
	Source       string `json:"source"`
	CgroupStatus string `json:"cgroup_status"`
	CgroupBytes  int64  `json:"cgroup_bytes"`
	GoLimitBytes int64  `json:"go_limit_bytes"`
	BudgetBytes  int64  `json:"budget_bytes"`
	UsedBytes    int64  `json:"used_bytes"`
	Editable     bool   `json:"editable"`
}

// 进程限制只在启动时检测。请求保留接收时的额度，缩容不撤销已经取得的预留。
type IngestBudget struct {
	automatic IngestMemory
	current   atomic.Pointer[IngestMemory]
	used      atomic.Int64
}

func NewIngestBudget(envMiB, savedMiB int) *IngestBudget {
	var cgroup int64
	status := "unknown"
	if runtime.GOOS == "linux" {
		cgroup, status = cgroupLimit(os.ReadFile)
	}
	b := &IngestBudget{automatic: memoryPolicy(cgroup, status, debug.SetMemoryLimit(-1), envMiB)}
	b.Apply(savedMiB)
	return b
}

func memoryPolicy(cgroup int64, status string, goLimit int64, envMiB int) IngestMemory {
	m := IngestMemory{CgroupBytes: cgroup, CgroupStatus: status, Source: "cap", BudgetBytes: 256 << 20}
	if cgroup > 0 && cgroup/16*3 <= m.BudgetBytes {
		m.Source, m.BudgetBytes = "cgroup", max(1, cgroup/16*3)
	}
	if goLimit != math.MaxInt64 {
		m.GoLimitBytes = goLimit
		if goLimit/4 < m.BudgetBytes {
			m.Source, m.BudgetBytes = "gomemlimit", max(1, goLimit/4)
		}
	} else if cgroup == 0 {
		m.Source, m.BudgetBytes, m.Editable = "default", 48<<20, true
	}
	if envMiB > 0 {
		m.Source, m.BudgetBytes, m.Editable = "environment", int64(envMiB)<<20, false
	}
	return m
}

func (b *IngestBudget) Apply(savedMiB int) {
	policy := b.automatic
	if policy.Editable && savedMiB >= 16 && savedMiB <= 4096 {
		policy.Source, policy.BudgetBytes = "settings", int64(savedMiB)<<20
	}
	b.current.Store(&policy)
}

func (b *IngestBudget) Snapshot() IngestMemory {
	m := *b.current.Load()
	m.UsedBytes = b.used.Load()
	return m
}

func (b *IngestBudget) TryReserve(n, limit int64) bool {
	for {
		used := b.used.Load()
		if n < 0 || n > limit-used {
			return false
		}
		if b.used.CompareAndSwap(used, used+n) {
			return true
		}
	}
}
func (b *IngestBudget) Release(n int64) { b.used.Add(-n) }

// cgroup v1 的 memory 控制器可单独挂载。v2 以及容器内的委派挂载都需要
// 把进程成员路径映射到实际挂载点，逐级取最小限制，不能只读 /sys/fs/cgroup。
func cgroupLimit(read func(string) ([]byte, error)) (int64, string) {
	groups, err := read("/proc/self/cgroup")
	if err != nil {
		return 0, "unknown"
	}
	mounts, err := read("/proc/self/mountinfo")
	if err != nil {
		return 0, "unknown"
	}
	kind, file, path := "cgroup2", "memory.max", ""
	for line := range strings.SplitSeq(string(groups), "\n") {
		fields := strings.SplitN(line, ":", 3)
		if len(fields) != 3 {
			continue
		}
		if slices.Contains(strings.Split(fields[1], ","), "memory") {
			kind, file, path = "cgroup", "memory.limit_in_bytes", fields[2]
			break
		}
		if fields[0] == "0" && fields[1] == "" {
			path = fields[2]
		}
	}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return 0, "unknown"
	}
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	var limit int64
	found, failed := false, false
	for line := range strings.SplitSeq(string(mounts), "\n") {
		left, right, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		fs := strings.Fields(right)
		if len(fs) < 3 || fs[0] != kind || (kind == "cgroup" && !slices.Contains(strings.Split(fs[2], ","), "memory")) {
			continue
		}
		fields := strings.Fields(left)
		if len(fields) < 5 {
			continue
		}
		root, base := unescape.Replace(fields[3]), unescape.Replace(fields[4])
		if !filepath.IsAbs(base) || !filepath.IsAbs(root) {
			continue
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || !filepath.IsLocal(rel) {
			// cgroup 名字空间中的 / 对应容器可见的挂载根。
			if path != "/" {
				continue
			}
			rel = "."
		}
		for dir := filepath.Join(base, rel); ; dir = filepath.Dir(dir) {
			raw, err := read(filepath.Join(dir, file))
			switch value := strings.TrimSpace(string(raw)); {
			case err != nil:
				// 统一层级的宿主根目录没有 memory.max。
				if kind == "cgroup2" && root == "/" && dir == base && os.IsNotExist(err) {
					if _, e := read(filepath.Join(dir, "cgroup.controllers")); e == nil {
						found = true
						break
					}
				}
				failed = true
			case kind == "cgroup2" && value == "max":
				found = true
			default:
				n, e := strconv.ParseInt(value, 10, 64)
				if e != nil || n < 0 {
					failed = true
					break
				}
				found = true
				// v1 用接近 LONG_MAX 的页对齐值表示无限制。
				if kind == "cgroup" && n >= 1<<60 {
					break
				}
				if limit == 0 || n < limit {
					limit = max(n, 1)
				}
			}
			if dir == base {
				break
			}
		}
	}
	if !found || failed {
		return limit, "unknown"
	}
	if limit > 0 {
		return limit, "limited"
	}
	return 0, "unlimited"
}
