package postgres

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// FirstArray 只包装批量写入的首列。pgx 将同一条语句的参数依次追加到编码
// 缓冲区，首列先为整批预留空间，避免遇到大正文时反复扩容、复制前面的列。
type FirstArray struct {
	Column pgtype.ArrayGetter
	Bytes  int
}

func configureArrayEncoding(_ context.Context, conn *pgx.Conn) error {
	m := conn.TypeMap()
	m.TryWrapEncodePlanFuncs = slices.Insert(m.TryWrapEncodePlanFuncs, 0, wrapFirstArray)
	return nil
}

func wrapFirstArray(value any) (pgtype.WrappedEncodePlanNextSetter, any, bool) {
	first, ok := value.(FirstArray)
	if !ok {
		return nil, nil, false
	}
	return &arrayPlan{}, first.Column, true
}

// 计划由连接复用，只保存 pgx 原有的数组编码器。容量按本次调用计算，
// 不保留批次数据，类型转换、NULL 和长度校验都交给原编码器。
type arrayPlan struct{ next pgtype.EncodePlan }

func (p *arrayPlan) SetNext(next pgtype.EncodePlan) { p.next = next }

func (p *arrayPlan) Encode(value any, buf []byte) ([]byte, error) {
	first := value.(FirstArray)
	return p.next.Encode(first.Column, slices.Grow(buf, first.Bytes))
}
