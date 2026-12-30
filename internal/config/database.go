package config

import (
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	SQLite   = "sqlite"
	Postgres = "postgres"
)

// Database 仅从主服务部署环境读取，连接凭据不经过管理 API 和命令行参数。
type Database struct {
	Driver           string
	URL              string `json:"-"`
	MaintenanceURL   string `json:"-"`
	MaxOpen, MaxIdle int
}

func LoadDatabase(lookup LookupEnv) (Database, error) {
	// 连接按需创建。短时并发回落后保留已预热的 PostgreSQL 连接，避免下一批
	// 重新建连和准备语句。调高最大连接数时，仍默认至多保留 20 条空闲连接。
	const defaultPoolSize = 20
	db := Database{Driver: SQLite, MaxOpen: defaultPoolSize, MaxIdle: defaultPoolSize}
	if lookup == nil {
		return db, nil
	}
	if v, _ := lookup("APP_DB_DRIVER"); v != "" {
		db.Driver = v
	}
	var err error
	if db.URL, err = readURL(lookup, "APP_DATABASE_URL"); err != nil {
		return Database{}, err
	}
	if db.MaintenanceURL, err = readURL(lookup, "APP_DATABASE_MAINTENANCE_URL"); err != nil {
		return Database{}, err
	}
	switch db.Driver {
	case SQLite:
		if db.URL != "" || db.MaintenanceURL != "" {
			return Database{}, errors.New("PostgreSQL URL provided without APP_DB_DRIVER=postgres")
		}
		return db, nil
	case Postgres:
	default:
		return Database{}, errors.New("APP_DB_DRIVER must be sqlite or postgres")
	}
	main, err := databaseTarget(db.URL)
	if err != nil {
		return Database{}, err
	}
	// 维护账号只能管理业务连接指向的同一实例、同一数据库。
	if db.MaintenanceURL != "" {
		target, err := databaseTarget(db.MaintenanceURL)
		if err != nil || target != main {
			return Database{}, errors.New("APP_DATABASE_MAINTENANCE_URL must use the same PostgreSQL host, port and database")
		}
	}
	if v, _ := lookup("APP_DB_MAX_OPEN_CONNS"); v != "" {
		db.MaxOpen, err = strconv.Atoi(v)
		if err != nil || db.MaxOpen < 1 {
			return Database{}, errors.New("APP_DB_MAX_OPEN_CONNS must be a positive integer")
		}
		db.MaxIdle = min(db.MaxOpen, db.MaxIdle)
	}
	if v, _ := lookup("APP_DB_MAX_IDLE_CONNS"); v != "" {
		db.MaxIdle, err = strconv.Atoi(v)
		if err != nil || db.MaxIdle < 0 || db.MaxIdle > db.MaxOpen {
			return Database{}, errors.New("APP_DB_MAX_IDLE_CONNS must be between 0 and APP_DB_MAX_OPEN_CONNS")
		}
	}
	db.URL = normalizeDatabaseURL(db.URL)
	if db.MaintenanceURL != "" {
		db.MaintenanceURL = normalizeDatabaseURL(db.MaintenanceURL)
	}
	return db, nil
}

// 明确默认端口和本地连接模式，避免 pgx 与外部工具各自继承不同的 PG* 环境变量。
func normalizeDatabaseURL(raw string) string {
	u, _ := url.Parse(raw)
	q := u.Query()
	if u.Port() == "" && q.Get("port") == "" {
		q.Set("port", "5432")
	}
	if q.Get("sslmode") == "" {
		q.Set("sslmode", "disable")
	} else if q.Get("sslmode") == "verify-full" && q.Get("sslrootcert") == "" {
		// pgx 默认使用系统 CA，libpq 还需要显式指定，避免业务能连接而备份失败。
		q.Set("sslrootcert", "system")
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func readURL(lookup LookupEnv, name string) (string, error) {
	raw, _ := lookup(name)
	path, _ := lookup(name + "_FILE")
	if path == "" {
		return raw, nil
	}
	if raw != "" {
		return "", errors.New("set only one of " + name + " and " + name + "_FILE")
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(data)) == "" {
		return "", errors.New("cannot read " + name + "_FILE or file is empty")
	}
	return strings.TrimSpace(string(data)), nil
}

// 仅允许 pgx 和 libpq 都能明确解析的单主机 URL，防止备份和运行时连接落到不同的库。
func databaseTarget(raw string) ([3]string, error) {
	var zero [3]string
	invalid := errors.New("expected a PostgreSQL URL with an explicit user, host and database")
	u, err := url.Parse(raw)
	if err != nil || u.User == nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.User.Username() == "" || u.Fragment != "" || len(u.Path) < 2 || strings.Contains(u.Path[1:], "/") {
		return zero, invalid
	}
	password, _ := u.User.Password()
	if strings.ContainsAny(u.User.Username(), "\x00\r\n") || strings.ContainsAny(password, "\x00\r\n") || strings.ContainsAny(u.Path, "\x00\r\n") {
		return zero, invalid
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return zero, invalid
	}
	for key, values := range q {
		switch key {
		case "sslmode", "sslrootcert", "sslcert", "sslkey", "host", "port", "connect_timeout":
		default:
			return zero, errors.New("unsupported PostgreSQL URL option")
		}
		if len(values) != 1 || values[0] == "" || strings.ContainsAny(values[0], "\x00\r\n") {
			return zero, invalid
		}
	}
	host, port := u.Hostname(), u.Port()
	if h := q.Get("host"); h != "" {
		if host != "" || !filepath.IsAbs(h) {
			return zero, invalid
		}
		host = h
	}
	if p := q.Get("port"); p != "" {
		if port != "" {
			return zero, invalid
		}
		port = p
	}
	if port == "" {
		port = "5432"
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if host == "" || strings.ContainsAny(host, ",\x00\r\n") || err != nil || number == 0 {
		return zero, invalid
	}
	local := filepath.IsAbs(host) || strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
	if mode := q.Get("sslmode"); mode != "verify-full" && !(local && (mode == "disable" || mode == "")) {
		return zero, errors.New("remote PostgreSQL requires sslmode=verify-full")
	}
	return [3]string{host, strconv.FormatUint(number, 10), u.Path}, nil
}

func (d Database) AdminURL() string {
	if d.MaintenanceURL != "" {
		return d.MaintenanceURL
	}
	return d.URL
}
