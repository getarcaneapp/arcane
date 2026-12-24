package pagination

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type (
	widget struct {
		ID   string `gorm:"primaryKey"`
		Name string `sortable:"true"`
	}
)

func newSkipCountTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&widget{}))
	for i := range 5 {
		require.NoError(t, db.Create(&widget{ID: string(rune('a' + i)), Name: string(rune('A' + i))}).Error)
	}
	return db
}

// A start that does not land on a page boundary used to be rounded down to the
// containing page: ?start=3&limit=2 returned rows 2-3 rather than 3-4.
func TestPaginateAndSortDB_HonoursUnalignedStart(t *testing.T) {
	db := newSkipCountTestDB(t)

	var got []widget
	resp, err := PaginateAndSortDB(QueryParams{
		Start: 3, Limit: 2,
		Sort: "Name", Order: "asc",
	}, db.Model(&widget{}), &got)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, "D", got[0].Name, "offset 3 must return the 4th row, not the start of its page")
	require.Equal(t, "E", got[1].Name)
	require.Equal(t, int64(5), resp.TotalItems)
}
