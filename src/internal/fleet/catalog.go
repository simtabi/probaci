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
	Files   map[string]Download `json:"files"` // by what they run on: "linux-arm64"
}

// Download is where an item is downloaded, and the checksum it has to have.
type Download struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// System is what an image can be made of.
type System struct {
	Name  string            // as commands name it
	Label string            // as people do
	Guest string            // linux | macos | windows
	From  map[string]string // by processor, as GitHub names those: VMPal's name for it
	Incus string            // Incus's name for it, for the processor it runs on
}

// Systems lists them. VMPal cannot run macOS for Intel.
var Systems = []System{
	{"ubuntu", "Ubuntu", "linux", map[string]string{"arm64": "download:ubuntu", "x64": "download:ubuntuIntel"}, "images:ubuntu/26.04"},
	{"centos", "CentOS Stream", "linux", map[string]string{"arm64": "download:centOS", "x64": "download:centOSIntel"}, "images:centos/10-Stream"},
	{"windows", "Windows", "windows", map[string]string{"arm64": "download:windows", "x64": "download:windowsIntel"}, ""},
	{"macos", "macOS", "macos", map[string]string{"arm64": "download:macOS"}, ""},
}

// Processors are those that images can be for.
var Processors = []string{"arm64", "x64"}

// GuestOf is what kind of system one is: linux, macos or windows.
func GuestOf(name string) string { return system(name).Guest }

func system(name string) System {
	for _, s := range Systems {
		if s.Name == name {
			return s
		}
	}
	return System{}
}

// GitHub's runner, from the notes of its release.
const (
	runnerVersion = "2.339.1"
	runnerARM64   = "e281e58381a03c67a5f4387b0323ac57c879e24872a46e14570b1ef0690f49d0"
	runnerX64     = "54f810059f43463d2caf9d57fec2fc04fab8f57fd207c6d77be57ff7f07ba11f"
)

// catalog is what can go into images. The checksums are those that each project publishes
// with its release, read on 2026-12-25. image/Dockerfile has the same tools. Where a
// project has no tool for Windows on arm64, that is the one for x64, which runs there too.
var catalog = []Item{
	{
		ID: "github", Name: "GitHub Actions", Kind: "runner", Version: runnerVersion, Licence: "MIT", Take: ".", Says: "bin/Runner.Listener --version",
		Files: map[string]Download{
			"linux-arm64":   {"https://github.com/actions/runner/releases/download/v" + runnerVersion + "/actions-runner-linux-arm64-" + runnerVersion + ".tar.gz", runnerARM64},
			"linux-x64":     {"https://github.com/actions/runner/releases/download/v" + runnerVersion + "/actions-runner-linux-x64-" + runnerVersion + ".tar.gz", runnerX64},
			"macos-arm64":   {"https://github.com/actions/runner/releases/download/v" + runnerVersion + "/actions-runner-osx-arm64-" + runnerVersion + ".tar.gz", "7858ee3f0b31047857e4d2a5ab1858ac57dc585152033cc3c806434376826962"},
			"windows-arm64": {"https://github.com/actions/runner/releases/download/v" + runnerVersion + "/actions-runner-win-arm64-" + runnerVersion + ".zip", "98e8d2782cdd2eb0738d58c721df71dd27bc2fd291c2fc322420d982424f4541"},
			"windows-x64":   {"https://github.com/actions/runner/releases/download/v" + runnerVersion + "/actions-runner-win-x64-" + runnerVersion + ".zip", "f9db00513c1fd98332b2a58c3a4ddc9598074e90f729f465c71a3057048ec54d"},
		},
	},
	{
		ID: "gitlab", Name: "GitLab", Kind: "runner", Version: "19.7.0", Licence: "MIT", Take: "", Says: "./gitlab --version",
		Files: map[string]Download{
			"linux-arm64":   {"https://gitlab-runner-downloads.s3.amazonaws.com/v19.7.0/binaries/gitlab-runner-linux-arm64", "496934e52fe0e86cd8b53e4bbcf69635f711f7a9f7f4e55b4257e5612ff13153"},
			"linux-x64":     {"https://gitlab-runner-downloads.s3.amazonaws.com/v19.7.0/binaries/gitlab-runner-linux-amd64", "b6136a264e6576c6ac9df727d1922d39988e85e6163f39009d8bc529d64e8aa1"},
			"macos-arm64":   {"https://gitlab-runner-downloads.s3.amazonaws.com/v19.7.0/binaries/gitlab-runner-darwin-arm64", "805456f26b95b4ea936ded84688e56abafe882ab25acdaedf7ca7d8b3042c521"},
			"windows-arm64": {"https://gitlab-runner-downloads.s3.amazonaws.com/v19.7.0/binaries/gitlab-runner-windows-arm64.exe", "4e40b0859906d9f9b2f8b58e99a23e942efb50c6175d182c892ad302e28b1282"},
			"windows-x64":   {"https://gitlab-runner-downloads.s3.amazonaws.com/v19.7.0/binaries/gitlab-runner-windows-amd64.exe", "77822bdcb1f6c53c4537548138a187cd0694a6d029f2d342b74db30588e5cfeb"},
		},
	},
	{
		ID: "gitea", Name: "Gitea", Kind: "runner", Version: "6.2.1", Licence: "MIT", Take: "", Says: "./gitea --version",
		Files: map[string]Download{
			"linux-arm64":   {"https://gitea.com/gitea/runner/releases/download/v6.2.1/gitea-runner-6.2.1-linux-arm64", "d3da600a01553fb0cd26b9ff78768e7bf0d25e546d91a2c00a26964bf0b4a757"},
			"linux-x64":     {"https://gitea.com/gitea/runner/releases/download/v6.2.1/gitea-runner-6.2.1-linux-amd64", "86e379c4b012f747c764a1e675e53dde6f6b9cccd728d570296f30287b71064e"},
			"macos-arm64":   {"https://gitea.com/gitea/runner/releases/download/v6.2.1/gitea-runner-6.2.1-darwin-arm64", "5bf803005e3fb951a7cc9e8a33d9c6d42215e10a2b95cc77abb4256448944a6d"},
			"windows-arm64": {"https://gitea.com/gitea/runner/releases/download/v6.2.1/gitea-runner-6.2.1-windows-arm64.exe", "f1d522b513e2e0e1864a2029b2c637b6b561ebf6bd8d22a02fc2d6f24873ba82"},
			"windows-x64":   {"https://gitea.com/gitea/runner/releases/download/v6.2.1/gitea-runner-6.2.1-windows-amd64.exe", "2a733d13c892166fc1e339d6f23ef68ba09bc47dddc65795d53e1ff96ffba15e"},
		},
	},
	{
		ID: "forgejo", Name: "Forgejo", Kind: "runner", Version: "12.13.3", Licence: "MIT", Take: "", Says: "./forgejo --version",
		Files: map[string]Download{
			"linux-arm64": {"https://code.forgejo.org/forgejo/runner/releases/download/v12.13.3/forgejo-runner-12.13.3-linux-arm64", "b8e844e0743eaa398ac875f3077223f14d07bd9dbe6ff08792bf2fd330ea9111"},
			"linux-x64":   {"https://code.forgejo.org/forgejo/runner/releases/download/v12.13.3/forgejo-runner-12.13.3-linux-amd64", "7f3cce915b922e6567272bf706d35c3b9cec6b69ed4d27340ace5cf52abdeefe"},
		},
	},
	{
		ID: "buildkite", Name: "Buildkite", Kind: "runner", Version: "4.25.0", Licence: "MIT", Take: ".", Says: "./buildkite-agent --version",
		Files: map[string]Download{
			"linux-arm64":   {"https://github.com/buildkite/agent/releases/download/v4.25.0/buildkite-agent-linux-arm64-4.25.0.tar.gz", "9b2d8bfc98a22fe9e6630903eaeb759d8fc8917daa58aac0563504f787fc545f"},
			"linux-x64":     {"https://github.com/buildkite/agent/releases/download/v4.25.0/buildkite-agent-linux-amd64-4.25.0.tar.gz", "cb1b5e5797d0b0e92010f63389e81833324f572f11ed79a945a51124ec7780f3"},
			"macos-arm64":   {"https://github.com/buildkite/agent/releases/download/v4.25.0/buildkite-agent-darwin-arm64-4.25.0.tar.gz", "0c88ccb62b50ac0d99521735cacd2f3a76eab67e03d22ab91e446a210e0c5b03"},
			"windows-arm64": {"https://github.com/buildkite/agent/releases/download/v4.25.0/buildkite-agent-windows-arm64-4.25.0.zip", "67eadc451b7ad8f3928b0ffba29aed544cd096b8bc4b880d62adf1d8a64b8822"},
			"windows-x64":   {"https://github.com/buildkite/agent/releases/download/v4.25.0/buildkite-agent-windows-amd64-4.25.0.zip", "5b23a93882313c8ac184997206b3219fd9609337c446878e211f3a49f253c4be"},
		},
	},
	{
		ID: "azure", Name: "Azure Pipelines", Kind: "runner", Version: "5.282.0", Licence: "MIT", Take: ".", Says: "bin/Agent.Listener --version",
		Files: map[string]Download{
			"linux-arm64":   {"https://download.agent.dev.azure.com/agent/5.282.0/vsts-agent-linux-arm64-5.282.0.tar.gz", "aafb00197384cfb9923e8c969205991d3a5b88d84b3be39257ebe8e5e89b47a8"},
			"linux-x64":     {"https://download.agent.dev.azure.com/agent/5.282.0/vsts-agent-linux-x64-5.282.0.tar.gz", "d7a8f9cc0241dbd2d1b26b7ee225ca518fd07e62176aa04668ef1a90a9e41188"},
			"macos-arm64":   {"https://download.agent.dev.azure.com/agent/5.282.0/vsts-agent-osx-arm64-5.282.0.tar.gz", "f52ab500087c8a5d903bc20e17b8af73634d30f7e64add8c3b07981b83d98ab0"},
			"windows-arm64": {"https://download.agent.dev.azure.com/agent/5.282.0/vsts-agent-win-arm64-5.282.0.zip", "2ff78c72faddae5090f105c81d65d5faaf7b9e796f0a2e4a26b0dcf77bcddb30"},
			"windows-x64":   {"https://download.agent.dev.azure.com/agent/5.282.0/vsts-agent-win-x64-5.282.0.zip", "19498d45074764c54ad3dc1e431ae9b80787a39f402361d48842d3b7e68379be"},
		},
	},
	{
		ID: "woodpecker", Name: "Woodpecker", Kind: "runner", Version: "3.21.0", Licence: "Apache-2.0", Take: ".", Says: "./woodpecker-agent --version",
		Files: map[string]Download{
			"linux-arm64": {"https://github.com/woodpecker-ci/woodpecker/releases/download/v3.21.0/woodpecker-agent_linux_arm64.tar.gz", "b772181c45607434d2fbb2b50cbdae99f3fd08e6aff47e218ed7f6ac3c0c1ad0"},
			"linux-x64":   {"https://github.com/woodpecker-ci/woodpecker/releases/download/v3.21.0/woodpecker-agent_linux_amd64.tar.gz", "eae3f45dde45926919017c45e873a82009d32f056df3ad4bbaf3c12946be39f7"},
			"macos-arm64": {"https://github.com/woodpecker-ci/woodpecker/releases/download/v3.21.0/woodpecker-agent_darwin_arm64.tar.gz", "210426b2547dfec34e16d431345c69f5859b2f832eccf4001b0dc9ec73e38412"},
			"windows-x64": {"https://github.com/woodpecker-ci/woodpecker/releases/download/v3.21.0/woodpecker-agent_windows_amd64.zip", "e44e25812ce0ba6559bcb7ddd70ccced30b7d5f95d388ede0c2c037da12b7885"},
		},
	},
	{ // CircleCI says nowhere under which licence; whoever connects it has its terms.
		ID: "circleci", Name: "CircleCI", Kind: "runner", Version: "3.1.16", Licence: "CircleCI's terms", Take: ".", Says: "./circleci-runner -v",
		Files: map[string]Download{
			"linux-arm64": {"https://circleci-binary-releases.s3.amazonaws.com/circleci-runner/3.1.16/circleci-runner_linux_arm64.tar.gz", "5f1c9becc3bde4c5fe5682f39f6325f566abee301f503de0d1cdd079b1f4142d"},
			"linux-x64":   {"https://circleci-binary-releases.s3.amazonaws.com/circleci-runner/3.1.16/circleci-runner_linux_amd64.tar.gz", "6122af05aea0633f152f1896090f847ac435170357c6a197beb9c8e433bea368"},
			"macos-arm64": {"https://circleci-binary-releases.s3.amazonaws.com/circleci-runner/3.1.16/circleci-runner_darwin_arm64.tar.gz", "c703eb7b868d97bce49397ef1fa6f19e8b1c6a6591c39893ac7d798fe589662f"},
		},
	},
	{
		ID: "actionlint", Name: "actionlint", Kind: "tool", Version: "1.7.12", Licence: "MIT", Take: "actionlint", Says: "actionlint -version",
		Files: map[string]Download{
			"linux-arm64":   {"https://github.com/rhysd/actionlint/releases/download/v1.7.12/actionlint_1.7.12_linux_arm64.tar.gz", "325e971b6ba9bfa504672e29be93c24981eeb1c07576d730e9f7c8805afff0c6"},
			"linux-x64":     {"https://github.com/rhysd/actionlint/releases/download/v1.7.12/actionlint_1.7.12_linux_amd64.tar.gz", "8aca8db96f1b94770f1b0d72b6dddcb1ebb8123cb3712530b08cc387b349a3d8"},
			"macos-arm64":   {"https://github.com/rhysd/actionlint/releases/download/v1.7.12/actionlint_1.7.12_darwin_arm64.tar.gz", "aba9ced2dee8d27fecca3dc7feb1a7f9a52caefa1eb46f3271ea66b6e0e6953f"},
			"windows-arm64": {"https://github.com/rhysd/actionlint/releases/download/v1.7.12/actionlint_1.7.12_windows_arm64.zip", "cadcf7ea4efe3a68728893813643cebe1185e5b1d4be5b96245f65c9a4d5ea41"},
			"windows-x64":   {"https://github.com/rhysd/actionlint/releases/download/v1.7.12/actionlint_1.7.12_windows_amd64.zip", "6e7241b51e6817ea6a047693d8e6fed13b31819c9a0dd6c5a726e1592d22f6e9"},
		},
	},
	{
		ID: "gitleaks", Name: "Gitleaks", Kind: "tool", Version: "8.30.1", Licence: "MIT", Take: "gitleaks", Says: "gitleaks version",
		Files: map[string]Download{
			"linux-arm64":   {"https://github.com/gitleaks/gitleaks/releases/download/v8.30.1/gitleaks_8.30.1_linux_arm64.tar.gz", "e4a487ee7ccd7d3a7f7ec08657610aa3606637dab924210b3aee62570fb4b080"},
			"linux-x64":     {"https://github.com/gitleaks/gitleaks/releases/download/v8.30.1/gitleaks_8.30.1_linux_x64.tar.gz", "551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb"},
			"macos-arm64":   {"https://github.com/gitleaks/gitleaks/releases/download/v8.30.1/gitleaks_8.30.1_darwin_arm64.tar.gz", "b40ab0ae55c505963e365f271a8d3846efbc170aa17f2607f13df610a9aeb6a5"},
			"windows-arm64": {"https://github.com/gitleaks/gitleaks/releases/download/v8.30.1/gitleaks_8.30.1_windows_arm64.zip", "b95f5e4f5c425cedca7ee203d9afd29597e692c4924a12ed42f970537c72cc0f"},
			"windows-x64":   {"https://github.com/gitleaks/gitleaks/releases/download/v8.30.1/gitleaks_8.30.1_windows_x64.zip", "d29144deff3a68aa93ced33dddf84b7fdc26070add4aa0f4513094c8332afc4e"},
		},
	},
	{
		ID: "grype", Name: "Grype", Kind: "tool", Version: "0.124.0", Licence: "Apache-2.0", Take: "grype", Says: "grype version",
		Files: map[string]Download{
			"linux-arm64":   {"https://github.com/anchore/grype/releases/download/v0.124.0/grype_0.124.0_linux_arm64.tar.gz", "aa47fcf12b17facbb55c7d620ce2eb819e2bc4a2fd3f1b5a67c416532cb5f145"},
			"linux-x64":     {"https://github.com/anchore/grype/releases/download/v0.124.0/grype_0.124.0_linux_amd64.tar.gz", "eac3d7bfde660dcf286c32da3e470e1dd957fe5fe31bf4b32967587b35fb28fe"},
			"macos-arm64":   {"https://github.com/anchore/grype/releases/download/v0.124.0/grype_0.124.0_darwin_arm64.tar.gz", "0b7a3ebc5060c8b5d45c3f888c8d51c7d07b722326618c4bd3b1cfcffc5ed2e8"},
			"windows-arm64": {"https://github.com/anchore/grype/releases/download/v0.124.0/grype_0.124.0_windows_amd64.zip", "e9d699622f579ee1b0d59b2bac2a1acdde839a47f7fe38226310c694c278bcbb"},
			"windows-x64":   {"https://github.com/anchore/grype/releases/download/v0.124.0/grype_0.124.0_windows_amd64.zip", "e9d699622f579ee1b0d59b2bac2a1acdde839a47f7fe38226310c694c278bcbb"},
		},
	},
	{
		ID: "hadolint", Name: "Hadolint", Kind: "tool", Version: "2.15.1", Licence: "GPL-3.0", Take: "", Says: "hadolint --version",
		Files: map[string]Download{
			"linux-arm64":   {"https://github.com/hadolint/hadolint/releases/download/v2.15.1/hadolint-linux-arm64", "f6198ef8090f404dbb771abfee086eb8c48ac177f30da7fd3510aca35b344b5d"},
			"linux-x64":     {"https://github.com/hadolint/hadolint/releases/download/v2.15.1/hadolint-linux-x86_64", "c7187db94eeeeca956519a6af171adc31453941a1e777961f6e680f697c8c507"},
			"macos-arm64":   {"https://github.com/hadolint/hadolint/releases/download/v2.15.1/hadolint-macos-arm64", "5c09f3213f8e40406abe048233d985eebef336d4a6a20021be47fadb6cf480a2"},
			"windows-arm64": {"https://github.com/hadolint/hadolint/releases/download/v2.15.1/hadolint-windows-x86_64.exe", "01d927294962b5387f9ead4f18679158452be4f17c765ad0bdffe5264b9c7b0a"},
			"windows-x64":   {"https://github.com/hadolint/hadolint/releases/download/v2.15.1/hadolint-windows-x86_64.exe", "01d927294962b5387f9ead4f18679158452be4f17c765ad0bdffe5264b9c7b0a"},
		},
	},
	{
		ID: "shfmt", Name: "shfmt", Kind: "tool", Version: "3.14.1", Licence: "BSD-3-Clause", Take: "", Says: "shfmt --version",
		Files: map[string]Download{
			"linux-arm64":   {"https://github.com/mvdan/sh/releases/download/v3.14.1/shfmt_v3.14.1_linux_arm64", "5f2db09dae91fca848f7adbdd014632e921a383863a2ad7e0450ad3aba0c6489"},
			"linux-x64":     {"https://github.com/mvdan/sh/releases/download/v3.14.1/shfmt_v3.14.1_linux_amd64", "76e77641faa025814b77f153b29796b8e6fa2fca03e0c76a691608b86c7ea7bf"},
			"macos-arm64":   {"https://github.com/mvdan/sh/releases/download/v3.14.1/shfmt_v3.14.1_darwin_arm64", "b7c872db63553ccffc7253aba3ed7d4885a27d83f1ba567b1138c6315a5847e5"},
			"windows-arm64": {"https://github.com/mvdan/sh/releases/download/v3.14.1/shfmt_v3.14.1_windows_amd64.exe", "13629ce28442ca80b6b5a819f7574ab39e1c28c6e26734ca816c9714e04851df"},
			"windows-x64":   {"https://github.com/mvdan/sh/releases/download/v3.14.1/shfmt_v3.14.1_windows_amd64.exe", "13629ce28442ca80b6b5a819f7574ab39e1c28c6e26734ca816c9714e04851df"},
		},
	},
	{
		ID: "syft", Name: "Syft", Kind: "tool", Version: "1.54.1", Licence: "Apache-2.0", Take: "syft", Says: "syft version",
		Files: map[string]Download{
			"linux-arm64":   {"https://github.com/anchore/syft/releases/download/v1.54.1/syft_1.54.1_linux_arm64.tar.gz", "dfdf0537610113edbefe1f1fc6548bc957b2d77439636ec824fcf0e10d46d054"},
			"linux-x64":     {"https://github.com/anchore/syft/releases/download/v1.54.1/syft_1.54.1_linux_amd64.tar.gz", "c069905b391cc4c20a5ba65ad5c10be2a7ba074f8ea6ad203e24d14e303dad47"},
			"macos-arm64":   {"https://github.com/anchore/syft/releases/download/v1.54.1/syft_1.54.1_darwin_arm64.tar.gz", "b4319c3abaa87a0170ab76ee83ea2260ca34b53aecfa3ab0dd5428d2319d744f"},
			"windows-arm64": {"https://github.com/anchore/syft/releases/download/v1.54.1/syft_1.54.1_windows_arm64.zip", "440019acac7c5b3b44edb8d224aa226b52aadca66a1c3a0a8d58a9525f675e36"},
			"windows-x64":   {"https://github.com/anchore/syft/releases/download/v1.54.1/syft_1.54.1_windows_amd64.zip", "8b56e8285e295e0bbed26eeea9b16ed51c493be97ccdf42dae6326c84fe8e19f"},
		},
	},
	{
		ID: "trivy", Name: "Trivy", Kind: "tool", Version: "0.76.1", Licence: "Apache-2.0", Take: "trivy", Says: "trivy --version",
		Files: map[string]Download{
			"linux-arm64":   {"https://github.com/aquasecurity/trivy/releases/download/v0.76.1/trivy_0.76.1_Linux-ARM64.tar.gz", "e174dff2a6dba5e3ae41f8d0537a6324405bd08132497340304c6b20e0f16a1f"},
			"linux-x64":     {"https://github.com/aquasecurity/trivy/releases/download/v0.76.1/trivy_0.76.1_Linux-64bit.tar.gz", "c7cbe3137fb8a48a17574bede3dd6beb16742d1e9772929940fc90082c39d9c0"},
			"macos-arm64":   {"https://github.com/aquasecurity/trivy/releases/download/v0.76.1/trivy_0.76.1_macOS-ARM64.tar.gz", "11a9b6cd2752011b54f01ea4bd0dbfa9f0c41dc6538d5a3f9d23955f471bf4e5"},
			"windows-arm64": {"https://github.com/aquasecurity/trivy/releases/download/v0.76.1/trivy_0.76.1_windows-64bit.zip", "1051f49cb22d5284f43425f72aad9cda63ca12ceb92e7caa06903490c82dc9bf"},
			"windows-x64":   {"https://github.com/aquasecurity/trivy/releases/download/v0.76.1/trivy_0.76.1_windows-64bit.zip", "1051f49cb22d5284f43425f72aad9cda63ca12ceb92e7caa06903490c82dc9bf"},
		},
	},
	// What Ubuntu has as packages.
	{
		ID: "git", Name: "Git", Kind: "tool", Version: "2.56.1.windows.2", Licence: "GPL-2.0", Take: "", Says: "git --version",
		Files: map[string]Download{
			"windows-arm64": {"https://github.com/git-for-windows/git/releases/download/v2.56.1.windows.2/Git-2.56.1.2-arm64.exe", "5ff5bb442ad5cfead030b4a3e490dc7e7d74b83f3a6b1ed85c8e66529c36cbff"},
			"windows-x64":   {"https://github.com/git-for-windows/git/releases/download/v2.56.1.windows.2/Git-2.56.1.2-64-bit.exe", "4666c08263a3d9e2b2631cc27a4b4b4fac67ce9815470b8fe10219dc09bd8b1f"},
		},
	},
	{
		ID: "pwsh", Name: "PowerShell", Kind: "tool", Version: "7.7.1", Licence: "MIT", Take: ".", Says: "pwsh -Version",
		Files: map[string]Download{
			"windows-arm64": {"https://github.com/PowerShell/PowerShell/releases/download/v7.7.1/PowerShell-7.7.1-win-arm64.zip", "b0717912547d5ec7c1cf02ab61543fe1034ac6d1e91a4bba96d317cab5b9fe42"},
			"windows-x64":   {"https://github.com/PowerShell/PowerShell/releases/download/v7.7.1/PowerShell-7.7.1-win-x64.zip", "8f4c3878c8da9a5a599c23294fd585ab3c4269a4ec140cf18b7904cdca132a48"},
		},
	},
	{
		ID: "jq", Name: "jq", Kind: "tool", Version: "1.8.2", Licence: "MIT", Take: "", Says: "jq --version",
		Files: map[string]Download{
			"windows-arm64": {"https://github.com/jqlang/jq/releases/download/jq-1.8.2/jq-windows-arm64.exe", "083b5377392bc57cf27052b6d20a2d927770683bca844632901ff38b4b7b0ac7"},
			"windows-x64":   {"https://github.com/jqlang/jq/releases/download/jq-1.8.2/jq-windows-amd64.exe", "a6fc67fedaf9128a3309a1e2ebb8b986aeccf70122ee46d2cb4849e423f0c627"},
		},
	},
	{
		ID: "shellcheck", Name: "ShellCheck", Kind: "tool", Version: "0.11.0", Licence: "GPL-3.0", Take: "shellcheck", Says: "shellcheck --version",
		Files: map[string]Download{
			"macos-arm64":   {"https://github.com/koalaman/shellcheck/releases/download/v0.11.0/shellcheck-v0.11.0.darwin.aarch64.tar.gz", "339b930feb1ea764467013cc1f72d09cd6b869ebf1013296ba9055ab2ffbd26f"},
			"windows-arm64": {"https://github.com/koalaman/shellcheck/releases/download/v0.11.0/shellcheck-v0.11.0.zip", "8a4e35ab0b331c85d73567b12f2a444df187f483e5079ceffa6bda1faa2e740e"},
			"windows-x64":   {"https://github.com/koalaman/shellcheck/releases/download/v0.11.0/shellcheck-v0.11.0.zip", "8a4e35ab0b331c85d73567b12f2a444df187f483e5079ceffa6bda1faa2e740e"},
		},
	},
	{
		ID: "go", Name: "Go", Kind: "language", Version: "1.27.5", Licence: "BSD-3-Clause", Take: ".", Says: "go version",
		Files: map[string]Download{
			"linux-arm64":   {"https://go.dev/dl/go1.27.5.linux-arm64.tar.gz", "6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb"},
			"linux-x64":     {"https://go.dev/dl/go1.27.5.linux-amd64.tar.gz", "174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91"},
			"macos-arm64":   {"https://go.dev/dl/go1.27.5.darwin-arm64.tar.gz", "fc3e42ad253316ca380b8c79650e5949a2070035240bcba14020400eef19d2b0"},
			"windows-arm64": {"https://go.dev/dl/go1.27.5.windows-arm64.zip", "b7e41817ec8dac63a69df507c489b0ea4d958e7fd14fd16e2cf3656b14abf2ef"},
			"windows-x64":   {"https://go.dev/dl/go1.27.5.windows-amd64.zip", "d32fac0b088b92c35df5c230fd5e8a71f3b68c5196c5c53dd349cbcb989e1847"},
		},
	},
	{
		ID: "node", Name: "Node.js", Kind: "language", Version: "26.15.1", Licence: "MIT", Take: ".", Says: "node --version",
		Files: map[string]Download{
			"linux-arm64":   {"https://nodejs.org/dist/v26.15.1/node-v26.15.1-linux-arm64.tar.gz", "445cbe20f8dd106dabd470c81bcb0f7758684dac81dc2b68dffcb8af6de927b5"},
			"linux-x64":     {"https://nodejs.org/dist/v26.15.1/node-v26.15.1-linux-x64.tar.gz", "1866b4e5a0116e006cdffd40c32980429760613406df18fa5e8900efd0a662cd"},
			"macos-arm64":   {"https://nodejs.org/dist/v26.15.1/node-v26.15.1-darwin-arm64.tar.gz", "61736b6519adcc3142aba5a7cffe0763cd750f96b58a27ea4c95f109d9fe6515"},
			"windows-arm64": {"https://nodejs.org/dist/v26.15.1/node-v26.15.1-win-arm64.zip", "41319cc1ed09ff2ec785fcc23343867d03e9479c5ebed3546a7fa50fb220729a"},
			"windows-x64":   {"https://nodejs.org/dist/v26.15.1/node-v26.15.1-win-x64.zip", "d2547f11d5f9b9d227c73ae32ce7c47ea9acfdf1fe77421268909c5e0c37de1e"},
		},
	},
}

// Catalog lists what can go into an image of any system.
func Catalog() []Item { return slices.Clone(catalog) }

// Lacks names the systems it does not exist for, in words.
func (it Item) Lacks() string {
	var none []string
	for _, s := range Systems {
		var missing []string
		for _, p := range Processors {
			if _, there := it.Files[s.Guest+"-"+p]; !there && s.From[p] != "" {
				missing = append(missing, p)
			}
		}
		switch len(missing) {
		case 0:
		case len(s.From):
			none = append(none, s.Label)
		default:
			none = append(none, s.Label+" on "+strings.Join(missing, " or "))
		}
	}
	return strings.Join(none, " or ")
}

// Choice is what someone wants in an image. Tools go into every one.
type Choice struct {
	Only      []string `json:"only,omitempty"` // runners, by ID; none named means all
	Languages bool     `json:"languages"`
}

// check says which of the chosen runners there are none of for a system.
func (c Choice) check(guest, processor string) error {
	var runners []string
	for _, it := range (Choice{}).Items(guest, processor) {
		if it.Kind == "runner" {
			runners = append(runners, it.ID)
		}
	}
	for _, id := range c.Only {
		if !slices.Contains(runners, id) {
			return fmt.Errorf("probaci has no runner %q for %s on %s; it has %s", id, guest, processor, strings.Join(runners, ", "))
		}
	}
	return nil
}

// Items are those of the catalog that the choice takes and that exist for a system.
func (c Choice) Items(guest, processor string) []Item {
	return slices.DeleteFunc(Catalog(), func(it Item) bool {
		_, there := it.Files[guest+"-"+processor]
		return !there || it.Kind == "language" && !c.Languages || it.Kind == "runner" && len(c.Only) > 0 && !slices.Contains(c.Only, it.ID)
	})
}

var (
	//go:embed install-linux.sh
	installLinux string
	//go:embed install-macos.sh
	installMacOS string
	//go:embed install-windows.ps1
	installWindows string
)

// Script is what runs in a VM of a system to put the choice into it.
func (c Choice) Script(guest string) (string, error) {
	text := map[string]string{"linux": installLinux, "macos": installMacOS, "windows": installWindows}[guest]
	if text == "" {
		return "", fmt.Errorf("probaci can put nothing into a %s VM", guest)
	}
	// Each processor's own list, in the words of the shell that reads it.
	begin, next, end := "  %s)\n", " \\\n      ", "    ;;\n"
	if guest == "windows" {
		begin, next, end = "if ($arch -eq '%s') {\n", " `\n      ", "}\n"
	}
	var add strings.Builder
	for _, processor := range Processors {
		items := c.Items(guest, processor)
		if len(items) == 0 {
			continue
		}
		fmt.Fprintf(&add, begin, processor)
		for _, it := range items {
			f := it.Files[guest+"-"+processor]
			fmt.Fprintf(&add, "    add %s %s %s '%s' '%s'%s%s%s%s\n", it.Kind, it.ID, it.Version, it.Take, it.Says, next, f.URL, next, f.SHA256)
		}
		add.WriteString(end)
	}
	languages := ""
	if c.Languages {
		languages = "yes"
	}
	return strings.NewReplacer("@LANGUAGES@", languages, "  # @ITEMS@\n", add.String()).Replace(text), nil
}
