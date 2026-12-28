package statsreg

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// A Japanese install translates the driver's name, so the English-name lookup
// finds nothing; the driver must still be found by its liz.stats.* checkpoints.
func TestFindStatsDriverJapaneseInstall(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery(regexp.QuoteMeta(statsDriverQueries[0])).WillReturnRows(sqlmock.NewRows([]string{"id", "name"}))
	mock.ExpectQuery(regexp.QuoteMeta(statsDriverQueries[1])).WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(3053, "MK119 v10 システムステータス"))
	id, err := findStatsDriver(context.Background(), db)
	if err != nil || id != 3053 {
		t.Fatalf("got %d, %v", id, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// ko/en installs keep the original single lookup.
func TestFindStatsDriverEnglishName(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectQuery(regexp.QuoteMeta(statsDriverQueries[0])).WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(3053, "MK119 v10 System Stats"))
	id, err := findStatsDriver(context.Background(), db)
	if err != nil || id != 3053 {
		t.Fatalf("got %d, %v", id, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// Two drivers reading liz.stats.* is ambiguous: refuse rather than guess.
func TestFindStatsDriverAmbiguousFallback(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectQuery(regexp.QuoteMeta(statsDriverQueries[0])).WillReturnRows(sqlmock.NewRows([]string{"id", "name"}))
	mock.ExpectQuery(regexp.QuoteMeta(statsDriverQueries[1])).WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(3053, "a").AddRow(9999, "b"))
	_, err := findStatsDriver(context.Background(), db)
	if err == nil || !strings.Contains(err.Error(), "필수 카탈로그가 없거나 중복입니다") {
		t.Fatalf("want ambiguity error, got %v", err)
	}
}
