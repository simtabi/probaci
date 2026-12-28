package runner

import (
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestJavaIsToldOfTheProxyAndSbtGetsARelay(t *testing.T) {
	name := testutil.Hex(t, 8)
	args := func(script, network string) string {
		return strings.Join(Container{Bin: "docker"}.Args(Spec{RunID: "r", Job: "j", Image: "img", Network: network, Caches: "/c", Proxy: "http://" + name + ":x@host.docker.internal:4000", Script: script}), " ")
	}
	mvn := args("mvn -B verify", "registry")
	for _, want := range []string{"-Dhttps.proxyHost=host.docker.internal", "-Dhttps.proxyPort=4000", "-Dhttps.proxyUser=" + name, "<username>" + name + "</username>"} {
		if !strings.Contains(mvn, want) {
			t.Errorf("Maven is not told %s", want)
		}
	}
	if strings.Contains(mvn, "Relay") {
		t.Error("Maven needs no relay")
	}
	sbt := args("sbt --batch test", "registry")
	for _, want := range []string{"java /tmp/Relay.java host.docker.internal 4000 " + name + " x", "-Dhttps.proxyHost=127.0.0.1", "-Dhttps.proxyPort=3128"} {
		if !strings.Contains(sbt, want) {
			t.Errorf("sbt gets no %s:\n%s", want, sbt)
		}
	}
	if off := args("sbt --batch test", "none"); strings.Contains(off, "Relay") || strings.Contains(off, "proxyHost") {
		t.Error("a job without a network was told of the proxy")
	}
}
