package storage

import (
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
)

// pgColumn 是行参数的只读列视图。pgx 编码数组时按步长读取原值，
// 不复制字符串，不再为每个单元格生成单独的 SQL 占位符和协议参数。
type pgColumn struct {
	values []any
	stride int
	dims   []pgtype.ArrayDimension
	zero   any
}

func (c pgColumn) Dimensions() []pgtype.ArrayDimension { return c.dims }
func (c pgColumn) Index(i int) any                     { return c.values[i*c.stride] }
func (c pgColumn) IndexType() any                      { return c.zero }

type arrayInsert struct {
	query string
	types []any
}

// 只处理项目固定的 INSERT 列名与单行模板。常量列保持原样，所有绑定列等长，
// 包括整列为 NULL 的可选字段也按明确类型传输。
func newArrayInsert(prefix, row string) arrayInsert {
	target := strings.TrimSuffix(prefix, " VALUES ")
	_, names, _ := strings.Cut(target, "(")
	columns := strings.Split(strings.TrimSuffix(names, ")"), ",")
	fields := strings.Split(strings.Trim(row, "()"), ",")
	var insert arrayInsert
	for i, name := range columns {
		if strings.TrimSpace(fields[i]) != "?" {
			continue
		}
		var zero any = ""
		cast := "text"
		switch strings.TrimSpace(name) {
		case "channel_config_version", "template_version", "priority", "max_attempts":
			zero, cast = 0, "integer"
		case "scheduled_at_ms", "expires_at_ms", "message_expires_at_ms", "available_at_ms", "created_at_ms", "updated_at_ms":
			zero, cast = int64(0), "bigint"
		}
		insert.types = append(insert.types, zero)
		fields[i] = "unnest(?::" + cast + "[])"
	}
	insert.query = postgres.Bind(target + " SELECT " + strings.Join(fields, ","))
	return insert
}

var pgIngestArrays = map[string]arrayInsert{
	messageInsert:  newArrayInsert(messageInsert, messageRow),
	deliveryInsert: newArrayInsert(deliveryInsert, deliveryRow),
}

func (a arrayInsert) statement(args []any, n int) ingestSQL {
	// 按一维二进制数组估算编码容量，每列 20 字节头，每个元素含 4 字节长度。
	// 估算同时用于分段发送，低估时编码器仍可按实际长度扩容。
	size := len(a.types)*20 + len(args)*4
	for _, v := range args {
		switch x := v.(type) {
		case string:
			size += len(x)
		case int64:
			size += 8
		case int:
			size += 4
		}
	}
	dims := []pgtype.ArrayDimension{{Length: int32(n), LowerBound: 1}}
	cols := make([]any, len(a.types))
	for i, zero := range a.types {
		column := pgColumn{values: args[i:], stride: len(cols), dims: dims, zero: zero}
		if i == 0 {
			cols[i] = postgres.FirstArray{Column: column, Bytes: size}
		} else {
			cols[i] = column
		}
	}
	return ingestSQL{query: a.query, args: cols, bytes: size}
}
