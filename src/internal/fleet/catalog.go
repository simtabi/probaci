package fleet

import (
	"fmt"
	"slices"
	"strings"

	_ "embed"
)

// Item is a program that goes into images: a CI service's runner, or a tool for jobs.
type Item struct {
	ID      string              `json:"id"`
	Name    string              `json:"name"`
	Kind    string              `json:"kind"` // runner | tool | language
	Version string              `json:"version"`
	Licence string              `json:"licence"`
	Take    string              `json:"-"`     // what is taken out of its archive; "." is all of it, "" says that it is no archive
	Says    string              `json:"-"`     // the command, in its folder, that prints its version
	Files   map[string]Download `json:"files"` // by processor
}

// Download is where an item is downloaded, and the checksum it has to have.
type Download struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// Processors are those that images can be for, as GitHub names them.
var Processors = []string{"arm64", "x64"}

// GitHub's runner, from the notes of its release.
const (
	runnerVersion = "2.339.1"
	runnerARM64   = "e281e58381a03c67a5f4387b0323ac57c879e24872a46e14570b1ef0690f49d0"
	runnerX64     = "54f810059f43463d2caf9d57fec2fc04fab8f57fd207c6d77be57ff7f07ba11f"
)

// linux is what can go into a Linux image. The checksums are those that each project
// publishes with its release, read on 2026-12-25. image/Dockerfile has the same tools.
var linux = []Item{
	{
		ID: "github", Name: "GitHub Actions", Kind: "runner", Version: runnerVersion, Licence: "MIT", Take: ".", Says: "bin/Runner.Listener --version",
		Files: map[string]Download{
			"arm64": {"https://github.com/actions/runner/releases/download/v" + runnerVersion + "/actions-runner-linux-arm64-" + runnerVersion + ".tar.gz", runnerARM64},
			"x64":   {"https://github.com/actions/runner/releases/download/v" + runnerVersion + "/actions-runner-linux-x64-" + runnerVersion + ".tar.gz", runnerX64},
		},
	},
	{
		ID: "gitlab", Name: "GitLab", Kind: "runner", Version: "19.7.0", Licence: "MIT", Take: "", Says: "./gitlab --version",
		Files: map[string]Download{
			"arm64": {"https://gitlab-runner-downloads.s3.amazonaws.com/v19.7.0/binaries/gitlab-runner-linux-arm64", "496934e52fe0e86cd8b53e4bbcf69635f711f7a9f7f4e55b4257e5612ff13153"},
			"x64":   {"https://gitlab-runner-downloads.s3.amazonaws.com/v19.7.0/binaries/gitlab-runner-linux-amd64", "b6136a264e6576c6ac9df727d1922d39988e85e6163f39009d8bc529d64e8aa1"},
		},
	},
	{
		ID: "gitea", Name: "Gitea", Kind: "runner", Version: "6.2.1", Licence: "MIT", Take: "", Says: "./gitea --version",
		Files: map[string]Download{
			"arm64": {"https://gitea.com/gitea/runner/releases/download/v6.2.1/gitea-runner-6.2.1-linux-arm64", "d3da600a01553fb0cd26b9ff78768e7bf0d25e546d91a2c00a26964bf0b4a757"},
			"x64":   {"https://gitea.com/gitea/runner/releases/download/v6.2.1/gitea-runner-6.2.1-linux-amd64", "86e379c4b012f747c764a1e675e53dde6f6b9cccd728d570296f30287b71064e"},
		},
	},
	{
		ID: "forgejo", Name: "Forgejo", Kind: "runner", Version: "12.13.3", Licence: "MIT", Take: "", Says: "./forgejo --version",
		Files: map[string]Download{
			"arm64": {"https://code.forgejo.org/forgejo/runner/releases/download/v12.13.3/forgejo-runner-12.13.3-linux-arm64", "b8e844e0743eaa398ac875f3077223f14d07bd9dbe6ff08792bf2fd330ea9111"},
			"x64":   {"https://code.forgejo.org/forgejo/runner/releases/download/v12.13.3/forgejo-runner-12.13.3-linux-amd64", "7f3cce915b922e6567272bf706d35c3b9cec6b69ed4d27340ace5cf52abdeefe"},
		},
	},
	{
		ID: "buildkite", Name: "Buildkite", Kind: "runner", Version: "4.25.0", Licence: "MIT", Take: ".", Says: "./buildkite-agent --version",
		Files: map[string]Download{
			"arm64": {"https://github.com/buildkite/agent/releases/download/v4.25.0/buildkite-agent-linux-arm64-4.25.0.tar.gz", "9b2d8bfc98a22fe9e6630903eaeb759d8fc8917daa58aac0563504f787fc545f"},
			"x64":   {"https://github.com/buildkite/agent/releases/download/v4.25.0/buildkite-agent-linux-amd64-4.25.0.tar.gz", "cb1b5e5797d0b0e92010f63389e81833324f572f11ed79a945a51124ec7780f3"},
		},
	},
	{
		ID: "azure", Name: "Azure Pipelines", Kind: "runner", Version: "5.282.0", Licence: "MIT", Take: ".", Says: "bin/Agent.Listener --version",
		Files: map[string]Download{
			"arm64": {"https://download.agent.dev.azure.com/agent/5.282.0/vsts-agent-linux-arm64-5.282.0.tar.gz", "aafb00197384cfb9923e8c969205991d3a5b88d84b3be39257ebe8e5e89b47a8"},
			"x64":   {"https://download.agent.dev.azure.com/agent/5.282.0/vsts-agent-linux-x64-5.282.0.tar.gz", "d7a8f9cc0241dbd2d1b26b7ee225ca518fd07e62176aa04668ef1a90a9e41188"},
		},
	},
	{
		ID: "woodpecker", Name: "Woodpecker", Kind: "runner", Version: "3.21.0", Licence: "Apache-2.0", Take: ".", Says: "./woodpecker-agent --version",
		Files: map[string]Download{
			"arm64": {"https://github.com/woodpecker-ci/woodpecker/releases/download/v3.21.0/woodpecker-agent_linux_arm64.tar.gz", "b772181c45607434d2fbb2b50cbdae99f3fd08e6aff47e218ed7f6ac3c0c1ad0"},
			"x64":   {"https://github.com/woodpecker-ci/woodpecker/releases/download/v3.21.0/woodpecker-agent_linux_amd64.tar.gz", "eae3f45dde45926919017c45e873a82009d32f056df3ad4bbaf3c12946be39f7"},
		},
	},
	{
		ID: "actionlint", Name: "actionlint", Kind: "tool", Version: "1.7.12", Licence: "MIT", Take: "actionlint", Says: "actionlint -version",
		Files: map[string]Download{
			"arm64": {"https://github.com/rhysd/actionlint/releases/download/v1.7.12/actionlint_1.7.12_linux_arm64.tar.gz", "325e971b6ba9bfa504672e29be93c24981eeb1c07576d730e9f7c8805afff0c6"},
			"x64":   {"https://github.com/rhysd/actionlint/releases/download/v1.7.12/actionlint_1.7.12_linux_amd64.tar.gz", "8aca8db96f1b94770f1b0d72b6dddcb1ebb8123cb3712530b08cc387b349a3d8"},
		},
	},
	{
		ID: "gitleaks", Name: "Gitleaks", Kind: "tool", Version: "8.30.1", Licence: "MIT", Take: "gitleaks", Says: "gitleaks version",
		Files: map[string]Download{
			"arm64": {"https://github.com/gitleaks/gitleaks/releases/download/v8.30.1/gitleaks_8.30.1_linux_arm64.tar.gz", "e4a487ee7ccd7d3a7f7ec08657610aa3606637dab924210b3aee62570fb4b080"},
			"x64":   {"https://github.com/gitleaks/gitleaks/releases/download/v8.30.1/gitleaks_8.30.1_linux_x64.tar.gz", "551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb"},
		},
	},
	{
		ID: "grype", Name: "Grype", Kind: "tool", Version: "0.124.0", Licence: "Apache-2.0", Take: "grype", Says: "grype version",
		Files: map[string]Download{
			"arm64": {"https://github.com/anchore/grype/releases/download/v0.124.0/grype_0.124.0_linux_arm64.tar.gz", "aa47fcf12b17facbb55c7d620ce2eb819e2bc4a2fd3f1b5a67c416532cb5f145"},
			"x64":   {"https://github.com/anchore/grype/releases/download/v0.124.0/grype_0.124.0_linux_amd64.tar.gz", "eac3d7bfde660dcf286c32da3e470e1dd957fe5fe31bf4b32967587b35fb28fe"},
		},
	},
	{
		ID: "hadolint", Name: "Hadolint", Kind: "tool", Version: "2.15.1", Licence: "GPL-3.0", Take: "", Says: "hadolint --version",
		Files: map[string]Download{
			"arm64": {"https://github.com/hadolint/hadolint/releases/download/v2.15.1/hadolint-linux-arm64", "f6198ef8090f404dbb771abfee086eb8c48ac177f30da7fd3510aca35b344b5d"},
			"x64":   {"https://github.com/hadolint/hadolint/releases/download/v2.15.1/hadolint-linux-x86_64", "c7187db94eeeeca956519a6af171adc31453941a1e777961f6e680f697c8c507"},
		},
	},
	{
		ID: "shfmt", Name: "shfmt", Kind: "tool", Version: "3.14.1", Licence: "BSD-3-Clause", Take: "", Says: "shfmt --version",
		Files: map[string]Download{
			"arm64": {"https://github.com/mvdan/sh/releases/download/v3.14.1/shfmt_v3.14.1_linux_arm64", "5f2db09dae91fca848f7adbdd014632e921a383863a2ad7e0450ad3aba0c6489"},
			"x64":   {"https://github.com/mvdan/sh/releases/download/v3.14.1/shfmt_v3.14.1_linux_amd64", "76e77641faa025814b77f153b29796b8e6fa2fca03e0c76a691608b86c7ea7bf"},
		},
	},
	{
		ID: "syft", Name: "Syft", Kind: "tool", Version: "1.54.1", Licence: "Apache-2.0", Take: "syft", Says: "syft version",
		Files: map[string]Download{
			"arm64": {"https://github.com/anchore/syft/releases/download/v1.54.1/syft_1.54.1_linux_arm64.tar.gz", "dfdf0537610113edbefe1f1fc6548bc957b2d77439636ec824fcf0e10d46d054"},
			"x64":   {"https://github.com/anchore/syft/releases/download/v1.54.1/syft_1.54.1_linux_amd64.tar.gz", "c069905b391cc4c20a5ba65ad5c10be2a7ba074f8ea6ad203e24d14e303dad47"},
		},
	},
	{
		ID: "trivy", Name: "Trivy", Kind: "tool", Version: "0.76.1", Licence: "Apache-2.0", Take: "trivy", Says: "trivy --version",
		Files: map[string]Download{
			"arm64": {"https://github.com/aquasecurity/trivy/releases/download/v0.76.1/trivy_0.76.1_Linux-ARM64.tar.gz", "e174dff2a6dba5e3ae41f8d0537a6324405bd08132497340304c6b20e0f16a1f"},
			"x64":   {"https://github.com/aquasecurity/trivy/releases/download/v0.76.1/trivy_0.76.1_Linux-64bit.tar.gz", "c7cbe3137fb8a48a17574bede3dd6beb16742d1e9772929940fc90082c39d9c0"},
		},
	},
	{
		ID: "go", Name: "Go", Kind: "language", Version: "1.27.5", Licence: "BSD-3-Clause", Take: ".", Says: "go version",
		Files: map[string]Download{
			"arm64": {"https://go.dev/dl/go1.27.5.linux-arm64.tar.gz", "6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb"},
			"x64":   {"https://go.dev/dl/go1.27.5.linux-amd64.tar.gz", "174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91"},
		},
	},
	{
		ID: "node", Name: "Node.js", Kind: "language", Version: "26.15.1", Licence: "MIT", Take: ".", Says: "node --version",
		Files: map[string]Download{
			"arm64": {"https://nodejs.org/dist/v26.15.1/node-v26.15.1-linux-arm64.tar.gz", "445cbe20f8dd106dabd470c81bcb0f7758684dac81dc2b68dffcb8af6de927b5"},
			"x64":   {"https://nodejs.org/dist/v26.15.1/node-v26.15.1-linux-x64.tar.gz", "1866b4e5a0116e006cdffd40c32980429760613406df18fa5e8900efd0a662cd"},
		},
	},
}

// Catalog lists what can go into an image.
func Catalog() []Item { return slices.Clone(linux) }

// Choice is what someone wants in an image. Tools go into every one.
type Choice struct {
	Only      []string `json:"only,omitempty"` // runners, by ID; none named means all
	Languages bool     `json:"languages"`
}

func (c Choice) check() error {
	var runners []string
	for _, it := range linux {
		if it.Kind == "runner" {
			runners = append(runners, it.ID)
		}
	}
	for _, id := range c.Only {
		if !slices.Contains(runners, id) {
			return fmt.Errorf("probaci has no runner %q; it has %s", id, strings.Join(runners, ", "))
		}
	}
	return nil
}

// Items are those of the catalog that the choice takes.
func (c Choice) Items() []Item {
	return slices.DeleteFunc(Catalog(), func(it Item) bool {
		return it.Kind == "language" && !c.Languages || it.Kind == "runner" && len(c.Only) > 0 && !slices.Contains(c.Only, it.ID)
	})
}

//go:embed install-linux.sh
var installLinux string

// Script is what runs as root in a VM to put the choice into it.
func (c Choice) Script() (string, error) {
	if err := c.check(); err != nil {
		return "", err
	}
	var add strings.Builder
	for _, arch := range Processors {
		fmt.Fprintf(&add, "  %s)\n", arch)
		for _, it := range c.Items() {
			f := it.Files[arch]
			fmt.Fprintf(&add, "    add %s %s %s '%s' '%s' \\\n      %s \\\n      %s\n", it.Kind, it.ID, it.Version, it.Take, it.Says, f.URL, f.SHA256)
		}
		add.WriteString("    ;;\n")
	}
	languages := ""
	if c.Languages {
		languages = "yes"
	}
	return strings.NewReplacer("@LANGUAGES@", languages, "  # @ITEMS@\n", add.String()).Replace(installLinux), nil
}
