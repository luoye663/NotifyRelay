// Package domain 定义接入与管理接口共用的业务数据。
package domain

// DeliverySummary 按任务统计当前状态。重放会创建独立任务，同一任务的多次尝试只计一次。
type DeliverySummary struct {
	Pending    int `json:"pending"`
	Processing int `json:"processing"`
	Retry      int `json:"retry"`
	Succeeded  int `json:"succeeded"`
	Dead       int `json:"dead"`
	Cancelled  int `json:"cancelled"`
	Skipped    int `json:"skipped"`
}
