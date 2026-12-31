package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPostgresCredentialsAndTargetIsolation(t *testing.T) {
	const source = "postgres://worker:private-value@db.example.test/relay?sslmode=verify-full"
	path := filepath.Join(t.TempDir(), "database.url")
	if err := os.WriteFile(path, []byte(source+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"APP_DB_DRIVER": Postgres, "APP_DATABASE_URL_FILE": path,
		"APP_DATABASE_MAINTENANCE_URL": "postgres://owner:private-value@db.example.test:5432/relay?sslmode=verify-full",
	}
	load := func() (Database, error) {
		return LoadDatabase(func(name string) (string, bool) { v, ok := env[name]; return v, ok })
	}
	opts, err := load()
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(opts)
	if err != nil || strings.Contains(string(body), "private-value") || opts.AdminURL() == opts.URL {
		t.Fatal("runtime and maintenance credentials must be distinct and excluded from JSON")
	}
	env["APP_DATABASE_URL"] = source
	if _, err = load(); err == nil {
		t.Fatal("accepted ambiguous credentials")
	}
	delete(env, "APP_DATABASE_URL_FILE")
	for _, invalid := range []string{
		strings.Replace(source, "verify-full", "disable", 1),
		strings.Replace(source, "/relay", "/other", 1),
		strings.Replace(source, "@db.", "@other.", 1),
		strings.Replace(source, "private-value", "private-value%0A", 1),
		source + "&sslmode=disable", source + "&hostaddr=127.0.0.1", source + "&options=search_path%3Dother",
	} {
		env["APP_DATABASE_URL"] = invalid
		if _, err = load(); err == nil || strings.Contains(err.Error(), "private-value") {
			t.Fatal("unsafe PostgreSQL option accepted or leaked a secret")
		}
	}
}
