package auth

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

func BenchmarkTokenRegistry(b *testing.B) {
	for _, count := range []int{100, 1000, 10000} {
		items := make([]APIToken, count)
		for i := range items {
			id := fmt.Sprintf("%026d", i)
			hash := sha256.Sum256([]byte(id))
			items[i] = APIToken{
				ID: id, Name: "benchmark", Hash: hash[:], Enabled: true,
				Scopes:            []string{"messages:send", "messages:send:direct"},
				AllowedChannelIDs: []string{"channel"},
			}
		}
		// 预先创建输入，只统计构建索引和替换单枚令牌的开销。
		b.Run(fmt.Sprintf("build/%d", count), func(b *testing.B) {
			var registry tokenRegistry
			b.ReportAllocs()
			for b.Loop() {
				registry.init(items)
			}
		})
		b.Run(fmt.Sprintf("replace/%d", count), func(b *testing.B) {
			var registry tokenRegistry
			registry.init(items)
			item := items[count/2]
			b.ReportAllocs()
			for b.Loop() {
				registry.replace(item)
			}
		})
	}
}
