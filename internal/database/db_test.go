package database

import (
	"strings"
	"testing"

	"github.com/lib/pq"
	"go.uber.org/zap"
)

// The quoting rules are lib/pq's, so the result has to parse there too.
func TestPostgresDSN(t *testing.T) {
	for name, tc := range map[string]struct {
		settings [][2]string
		want     string
	}{
		"plain":            {[][2]string{{"host", "db"}, {"password", "secret"}}, `host='db' password='secret'`},
		"space":            {[][2]string{{"password", "a b"}, {"dbname", "app"}}, `password='a b' dbname='app'`},
		"backslash":        {[][2]string{{"password", `a\b\`}, {"dbname", "app"}}, `password='a\\b\\' dbname='app'`},
		"quote":            {[][2]string{{"password", `'a'b`}}, `password='\'a\'b'`},
		"empty is omitted": {[][2]string{{"host", "db"}, {"port", ""}, {"user", "app"}}, `host='db' user='app'`},
	} {
		t.Run(name, func(t *testing.T) {
			got := postgresDSN(tc.settings)
			if got != tc.want {
				t.Errorf("postgresDSN() = %s, want %s", got, tc.want)
			}
			if _, err := pq.NewConnector(got); err != nil {
				t.Errorf("lib/pq can't read %s: %v", got, err)
			}
		})
	}
}

func TestDatabaseTypeDefaultsToPostgres(t *testing.T) {
	t.Setenv("DB_TYPE", "")
	if got := databaseType(); got != "postgres" {
		t.Fatalf("databaseType() = %q, want postgres", got)
	}
}

func TestDatabaseTypeUsesConfiguredValue(t *testing.T) {
	t.Setenv("DB_TYPE", "sqlite3")
	if got := databaseType(); got != "sqlite3" {
		t.Fatalf("databaseType() = %q, want sqlite3", got)
	}
}

func TestNewClientRefusesAnotherDatabase(t *testing.T) {
	t.Setenv("DB_PASSWORD", "secret")
	t.Setenv("DB_TYPE", "mysql")
	_, _, err := NewClient(zap.NewNop())
	if err == nil || !strings.Contains(err.Error(), `"mysql"`) || !strings.Contains(err.Error(), "postgres") {
		t.Fatalf("NewClient() error = %v, want one that names mysql and the supported postgres", err)
	}
}

func TestDatabaseTypeTrimsEmptyConfiguration(t *testing.T) {
	t.Setenv("DB_TYPE", "   ")
	if got := databaseType(); got != "postgres" {
		t.Fatalf("databaseType() = %q, want postgres", got)
	}
}
