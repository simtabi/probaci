package runner_test

import (
	"os"
	"testing"

	"github.com/simtabi/probaci/src/internal/testutil"
)

// Isolated once for all tests, so that they can run side by side.
func TestMain(m *testing.M) { os.Exit(testutil.Isolated(m)) }
