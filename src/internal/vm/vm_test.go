package vm_test

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/vm"
)

type rec struct{ calls []string }

func (r *rec) run(out string) vm.Commander {
	return func(_ context.Context, dir string, _ io.Reader, w io.Writer, name string, args ...string) error {
		r.calls = append(r.calls, strings.TrimSpace(dir+" "+name+" "+strings.Join(args, " ")))
		if w != nil {
			io.WriteString(w, out)
		}
		return nil
	}
}

func TestParallels(t *testing.T) {
	r := &rec{}
	p, _ := vm.For("parallels", r.run("{a1b2} *clean\n  {c3d4} other\n"))
	v := config.VM{Provider: "parallels", Name: "ubuntu-ci", Snapshot: "clean"}
	if err := p.Reset(context.Background(), v); err != nil {
		t.Fatal(err)
	}
	_ = p.Start(context.Background(), v)
	_ = p.Stop(context.Background(), v)
	want := []string{"prlctl snapshot-list ubuntu-ci --tree", "prlctl snapshot-switch ubuntu-ci --id {a1b2}", "prlctl start ubuntu-ci", "prlctl stop ubuntu-ci --kill"}
	if strings.Join(r.calls, "|") != strings.Join(want, "|") {
		t.Fatalf("argv:\n%v\nwant\n%v", r.calls, want)
	}
	r.calls = nil
	_ = p.Reset(context.Background(), config.VM{Name: "x", Snapshot: "{ffff}"})
	if len(r.calls) != 1 || r.calls[0] != "prlctl snapshot-switch x --id {ffff}" {
		t.Fatalf("explicit ID should skip the lookup: %v", r.calls)
	}
	if _, err := p.SSHArgs(context.Background(), v); err == nil {
		t.Fatal("parallels needs ssh: set")
	}
}

func TestVMwareAndVagrant(t *testing.T) {
	r := &rec{}
	p, _ := vm.For("vmware", r.run("10.0.0.5\n"))
	v := config.VM{Provider: "vmware", Name: "/vms/win.vmx", Snapshot: "clean"}
	_ = p.Reset(context.Background(), v)
	_ = p.Start(context.Background(), v)
	ssh, _ := p.SSHArgs(context.Background(), v)
	if !strings.Contains(r.calls[0], "revertToSnapshot /vms/win.vmx clean") || !strings.Contains(r.calls[1], "start /vms/win.vmx nogui") || ssh[len(ssh)-1] != "ci@10.0.0.5" {
		t.Fatalf("vmware: %v %v", r.calls, ssh)
	}
	r = &rec{}
	g, _ := vm.For("vagrant", r.run(""))
	vv := config.VM{Provider: "vagrant", Name: "default", Snapshot: "clean", Dir: "/proj/vm"}
	_ = g.Reset(context.Background(), vv)
	ssh, _ = g.SSHArgs(context.Background(), vv)
	if r.calls[0] != "/proj/vm vagrant snapshot restore default clean" || strings.Join(ssh, " ") != "vagrant ssh default -c" {
		t.Fatalf("vagrant: %v %v", r.calls, ssh)
	}
	if _, err := vm.For("hyperv", nil); err == nil {
		t.Fatal("unknown provider")
	}
}
