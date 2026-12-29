package cli_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/simtabi/probaci/src/internal/cli"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// In a job's container the relay runs as a user who may not read the image's home.
func TestTheRelayStartsWithoutReadingSettings(t *testing.T) {
	testutil.RequireListen(t)
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return // neither refuses a read by the file's mode
	}
	home := t.TempDir()
	t.Setenv("PROBACI_CONFIG_DIR", home)
	testutil.Write(t, home, map[string]string{"config.yml": "banner: false\n"})
	if err := os.Chmod(filepath.Join(home, "config.yml"), 0); err != nil {
		t.Fatal(err)
	}
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"probaci", "replay-relay", "--listen", "127.0.0.1:0"}
	if code := cli.Execute(); code != 0 { // its input is empty, so it ends at once
		t.Errorf("exit %d", code)
	}
	os.Args = []string{"probaci", "status"}
	if code := cli.Execute(); code == 0 {
		t.Error("the settings were readable, so this proved nothing")
	}
}
