package rest

import (
	"fmt"
	"os"
	"testing"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/internal/pgtest"
)

// TestMain registers the test models once, for every test, and gives the
// package a fresh Postgres database.
func TestMain(m *testing.M) {
	if err := painless.Setup(painless.App(testApp, testModels()...)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(pgtest.Main(m))
}
