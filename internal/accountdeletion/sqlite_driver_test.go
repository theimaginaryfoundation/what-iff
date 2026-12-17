package accountdeletion

import (
	"github.com/google/uuid"

	_ "github.com/mattn/go-sqlite3"
)

// The purge test runs on SQLite through the CGO driver, like the datastore tests (CI only on
// machines without a C compiler).
const testSQLiteDriver = "sqlite3"

func testSQLiteDSN() string {
	return "file:" + uuid.NewString() + "?mode=memory&cache=shared&_fk=1"
}
