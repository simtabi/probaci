package config

import "fmt"

// DefaultImages maps a detector's image key to a build image pinned by the digest of
// its multi-arch index, so arm64 and amd64 hosts resolve the same tag to their own
// architecture. Resolved from the registries on 2026-11-04 (docs/images.md has the
// command). Debian slim (glibc) is the default; see docs/images.md for when Alpine
// (musl) is safe. node, python and php follow image/Dockerfile's stages, which
// Dependabot updates (node:26, python:3.15, php:8.6 from Dependabot #36, 2026-12-30);
// TestToolsImageStagesMatchTheJobDefaults keeps the two in step.
var DefaultImages = map[string]string{
	"base":     "debian:trixie-slim@sha256:f6b08b09a05725f9431502d3b5714f5c4576e82c1a84fa1debe0c24a7e0c3ec4",
	"golang":   "golang:1.27-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50",
	"node":     "node:26-trixie-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e",
	"bun":      "oven/bun:1-slim@sha256:1846adf22496bd711036aae8be147e57bdebbaea2e5264e3e0b5af1db187d9a4",
	"python":   "python:3.15-slim-trixie@sha256:0f67aa500f18586fe4e9bb124c4431661e28e5254fddab76027fc8b8fc751b8a",
	"php":      "php:8.6-cli-trixie@sha256:a0db6ef9e38b73a8f87ea30c1797bbb7425f4213488c98d43a25d989916b0a50",
	"composer": "composer:2@sha256:5190d9b445add2fa26090108273cb1ef1e1af98175201c737b85b3c4f90fbf7c",
	"rust":     "rust:1-slim-trixie@sha256:ea0999ff67355d958b8799b6751c879a6d770076d26047dca66f6e51e77930d3",
	// With Git, which cargo-deny fetches its list of vulnerabilities with; resolved 2026-12-28.
	"rust-git":  "rust:1-trixie@sha256:d8efef4176c256ac3b3a94cb964ce570e37906df5a818b4e8a0993a886b5932f",
	"temurin":   "eclipse-temurin:21-jdk@sha256:ebfbb18d11ff163ee83b21258acf12248af48d22a0fdfdc68fa1a1516c05976a",
	"dotnet":    "mcr.microsoft.com/dotnet/sdk:10.0@sha256:de4fe90a98845d75910b9769662465c84de1a934665c431279d1382b2bddc02b",
	"ruby":      "ruby:3.4-trixie@sha256:91a3d72825fc895c2dc4a3216a5c354e67a6989ae1d009229bb6904d25ac9bf0",
	"swift":     "swift:6.2@sha256:e508ef1e4be68087f720de622b91cbf1e32799a7aa96134b35e6f1a1d656db7a",
	"dart":      "dart:stable@sha256:517cbeb4612c4dff11c983edea521d5aef3f47a674c23684fad5e89803ca5b1c",
	"flutter":   "", // no official multi-arch Flutter image; set one in .probaci.yml or run in a VM
	"elixir":    "elixir:1.18@sha256:655f4e816c97653eba05f9f87b66c004ea55819854d4924c86bfc5236199cb5e",
	"terraform": "hashicorp/terraform:1.13@sha256:6bbb82d575aa7bd4f0a2c6e3a0838ab9590426c08a71d7a2783643f01004d356",
	// Resolved 2026-12-28. clang, scala and r have no official image; these are the usual ones.
	"maven":       "maven:3-eclipse-temurin-21@sha256:f730a52ec8fe6a7d1de467e7e06f5dc002691ef6c631ef6b7fb166f56b6e1ba2",
	"gradle":      "gradle:9-jdk21@sha256:19299915aea1616dbc8d366516f60ca5f7c0d6f150b36146c9ba00bb801e2ed2",
	"deno":        "denoland/deno:debian-2.6.0@sha256:21385aa712aa2abce8f60d5c9446dd8c26102df439eaf9de2108846103ee42c4",
	"clang":       "silkeh/clang:21@sha256:931505569a4d4ad054f0cadede5544617cb056a48b31db3817143709025fe811",
	"buf":         "bufbuild/buf:1.60.0@sha256:edf71e8832862ae1b1cbbcea245231383fb66ad1b19dbb40fca74f02482b21f1",
	"kubeconform": "ghcr.io/yannh/kubeconform:latest-alpine@sha256:6b90a5f23d846140ce0194fe050b1995e546eba938f3a6bf10c039dd5e24588f",
	"opentofu":    "ghcr.io/opentofu/opentofu:1.11@sha256:6913ba3b281b0b7d2c2cb286e3aaf64d48c8c113e692218066b1b308fa2a2c8a",
	"gleam":       "ghcr.io/gleam-lang/gleam:v1.16.0-erlang-alpine@sha256:3897eb3e21e564cbb4f1cc8627da370f8541225772b5a6f482bbba7dbdd50716",
	"erlang":      "erlang:28@sha256:a352701da4ba68f5b29e3794e6cfbaa5ba09946a8a5404c41738a64727f9a7de",
	"clojure":     "clojure:temurin-21-tools-deps@sha256:0ca03aa0ac91d5da69332e4c77ff3c2c431aa74885532ea5e064b9161bd695f7",
	"haskell":     "haskell:9.10@sha256:365e1baa8ddcde41b5187c3b9b4254c876fe397330b494b71cec48922ce99310",
	"julia":       "julia:1.12@sha256:a1fbd9d099a0517bdb70e7471955f09dc92beb822e7a5a74938f7ec8d5682693",
	"r":           "rocker/r-ver:4.5@sha256:f5a72ffeea7ed592b2a5990f87101beef8ef3cae0e4ff7327088e80368f0aef9",
	"perl":        "perl:5.42@sha256:6813c28f98c148359403dfde8c5afbb91ffeb39b761832352377fb477bdfc270",
	"crystal":     "crystallang/crystal:1.19-alpine@sha256:05fccdb3d37f2c9f1dde9d675c832a3df2e9127ff154eaba6762956f303e454d",
	// Resolved 2026-12-28 too. python-full has a compiler, for Meson and the C in Lua's rocks;
	// pest has Composer, Git and PCOV, which Pest's --tia needs.
	"python-full": "python:3.15-trixie@sha256:75ff2c421ef26d5a83ea3bfa5296d8fb66942745325809744f930547dc74067d",
	"pest":        "jakzal/phpqa:php8.5@sha256:333732c60273ff85ff0ac8cceca4eed263d6fd4f4d89735a6c1cfcd7232934eb",
	"ocaml":       "ocaml/opam:debian-13-ocaml-5.3@sha256:cafa9d27c295a906f8352bda7f585dbc78b2f762914fdaa3f8584030c6a8004d",
	"nim":         "nimlang/nim:2.4.4@sha256:b1a122dab489df93c0d16aaf3875933f756f8241e3e4932296d7727b26b0a127",
	"foundry":     "ghcr.io/foundry-rs/foundry:v1.5.1@sha256:043752653d5be351c71709091b3db97c4421c907eb40ea294195e7f532aadf46",
	"scala":       "sbtscala/scala-sbt:eclipse-temurin-21.0.8_9_1.11.7_3.7.3@sha256:fcdd8b9bfed60398f0d190c17f8032f55a56e4041bb23c2c18bde1512b8e3c72",
	"osv-scanner": "ghcr.io/google/osv-scanner:v2.3.0@sha256:6421cdd773a54fad5fd991895b4f3840beba55a2f30a8182185919e13979a2c8",
	"zizmor":      "ghcr.io/zizmorcore/zizmor:1.18.0@sha256:c5bbdb28b75702f181695d7a878e562ccb5c0a01847db87edda7476908d73dd6",
	"groovy":      "groovy:5-jdk21-alpine@sha256:28b28ccf0a828242d2236cdaf390cb21b774b114c4a3e3fe9c623f76d58be2e4",
	"nix":         "nixos/nix:2.36.1@sha256:c6d705b3a31501522d4492c4c136d785618a593ea0f30a6be1cbf3e5d8e0fc90",
	// Semgrep publishes one image per release; resolved 2026-12-22.
	"semgrep": "semgrep/semgrep:1.190.0@sha256:7addb2e70ff1a67e571b3b5ace219c6148b3cb0ba533008a6e1cf5d6ef164402",
	"alpine":  "alpine:3.22@sha256:2e0b81d60597f449baa56dc25d355367869d2dca4cd57e866f1e2b52af3eb55f",
	// tools is probaci's own image (image/Dockerfile): linters and scanners on Debian slim.
	"tools": ToolsImage,
}

// ToolsImage is probaci's own tools image, built on this machine from a
// probaci checkout (ToolsImageBuild) and never pulled: binaries ship on the
// GitHub release only, so no registry carries it (owner, 2026-11-13). The
// localhost/ name has no registry behind it, and the container runner passes
// --pull never for it and checks it exists before a job starts.
const ToolsImage = "localhost/probaci:tools"

// ToolsImageBuild is the command that builds ToolsImage, run in a probaci
// checkout: `make tools-image` (image/Dockerfile's tools stage, this host's
// platform, loaded into the local image store).
const ToolsImageBuild = "git clone https://github.com/simtabi/probaci ~/src/probaci && make -C ~/src/probaci tools-image"

// LegacyToolsImage was the tools image's default until 2026-11-13. It was
// never published, and configs that `probaci init` wrote before then still
// name it, so Config.Image reads it as ToolsImage: nothing pulls it.
//
// Deprecated: kept only so those configs keep working; use ToolsImage. It can
// go once no supported config names it (not before probaci v1.0.0).
const LegacyToolsImage = "ghcr.io/simtabi/local-ci:tools"

// RuntimeImages are the recommended final stages for a project's own Dockerfile.
var RuntimeImages = map[string]string{
	"static": "gcr.io/distroless/static-debian13:nonroot@sha256:25ac8f0c3b2334a9eb05452266bd4697864a8c8ef0ef71e5e6480d7f92868329",
	"base":   "gcr.io/distroless/base-debian13:nonroot@sha256:9039a88709bcc2bacf5a2faac331d65dd6840f763f225ad9594cc0c67bcd0fba",
}

// httpProbe asks a page whether a word is in it, for an image that has bash and no program
// that fetches pages.
func httpProbe(port int, page, word string) []string {
	return []string{"bash", "-c", fmt.Sprintf(`exec 3<>/dev/tcp/127.0.0.1/%d; printf 'GET %s HTTP/1.0\r\n\r\n' >&3; grep -q %s <&3`, port, page, word)}
}

// ServiceImages back integration tests. $PROBACI_SERVICE_PASSWORD is generated per run
// and handed to the job, so no password is ever written down.
// Service tags are not digest-pinned by default; `probaci doctor` lists every unpinned image.
var ServiceImages = map[string]Service{
	// Over TCP: while it creates the database, the image runs a server on the socket only.
	"postgres": {Image: "postgres:17-trixie", Env: map[string]string{"POSTGRES_PASSWORD": "$PROBACI_SERVICE_PASSWORD", "POSTGRES_DB": "app"}, Port: 5432, Tmpfs: "/var/lib/postgresql/data",
		Ready: []string{"pg_isready", "-h", "127.0.0.1", "-U", "postgres"}},
	"pgvector": {Image: "pgvector/pgvector:pg17", Env: map[string]string{"POSTGRES_PASSWORD": "$PROBACI_SERVICE_PASSWORD", "POSTGRES_DB": "app"}, Port: 5432, Tmpfs: "/var/lib/postgresql/data",
		Ready: []string{"pg_isready", "-h", "127.0.0.1", "-U", "postgres"}},
	"mysql": {Image: "mysql:8.4", Env: map[string]string{"MYSQL_ROOT_PASSWORD": "$PROBACI_SERVICE_PASSWORD", "MYSQL_DATABASE": "app"}, Port: 3306, Tmpfs: "/var/lib/mysql",
		Ready: []string{"mysqladmin", "ping", "-h", "127.0.0.1", "--silent"}},
	"mariadb": {Image: "mariadb:11.8", Env: map[string]string{"MARIADB_ROOT_PASSWORD": "$PROBACI_SERVICE_PASSWORD", "MARIADB_DATABASE": "app"}, Port: 3306, Tmpfs: "/var/lib/mysql",
		Ready: []string{"mariadb-admin", "ping", "-h", "127.0.0.1", "--silent"}},
	// Its licence is for whoever uses it to accept, so a job says that it is missing until they do.
	"mssql": {Image: "mcr.microsoft.com/mssql/server:2022-latest", Platform: "linux/amd64", Env: map[string]string{"ACCEPT_EULA": "", "MSSQL_SA_PASSWORD": "$PROBACI_SERVICE_PASSWORD"}, Port: 1433,
		Ready: []string{"bash", "-c", `SQLCMDPASSWORD=$MSSQL_SA_PASSWORD exec /opt/mssql-tools18/bin/sqlcmd -C -S 127.0.0.1 -U sa -b -Q "SELECT 1"`}},
	// One set of tables for all, whatever key and region a client names.
	"dynamodb": {Image: "amazon/dynamodb-local:3.3.2", Command: []string{"-jar", "DynamoDBLocal.jar", "-inMemory", "-sharedDb", "-disableTelemetry"}, Port: 8000,
		Ready: httpProbe(8000, "/", "MissingAuthenticationToken")},
	"mongo": {Image: "mongo:8", Port: 27017, Tmpfs: "/data/db",
		Ready: []string{"mongosh", "--quiet", "--eval", "db.runCommand({ping:1})"}},
	"cassandra": {Image: "cassandra:5", Env: map[string]string{"MAX_HEAP_SIZE": "512M", "HEAP_NEWSIZE": "128M"}, Port: 9042,
		Ready: []string{"cqlsh", "-e", "DESCRIBE CLUSTER"}},
	// At its own name: while it creates the database it listens on 127.0.0.1 only.
	"clickhouse": {Image: "clickhouse/clickhouse-server:25.8-alpine", Env: map[string]string{"CLICKHOUSE_USER": "app", "CLICKHOUSE_PASSWORD": "$PROBACI_SERVICE_PASSWORD", "CLICKHOUSE_DB": "app"}, Port: 8123,
		Ready: []string{"sh", "-c", "wget -q -O /dev/null http://$(hostname):8123/ping"}},
	"neo4j": {Image: "neo4j:5-community", Env: map[string]string{"NEO4J_AUTH": "neo4j/$PROBACI_SERVICE_PASSWORD"}, Port: 7687,
		Ready: []string{"wget", "-q", "-O", "/dev/null", "http://127.0.0.1:7474"}},
	"redis": {Image: "redis:8-alpine", Port: 6379,
		Ready: []string{"redis-cli", "ping"}},
	"valkey": {Image: "valkey/valkey:9-alpine", Port: 6379,
		Ready: []string{"valkey-cli", "ping"}},
	"memcached": {Image: "memcached:1.6-alpine", Port: 11211,
		Ready: []string{"sh", "-c", "echo version | nc -w 1 127.0.0.1 11211 | grep -q VERSION"}},
	// Not with its own tools: before the server runs they make its cookie as root, and it stops.
	"rabbitmq": {Image: "rabbitmq:4-alpine", Port: 5672,
		Ready: []string{"nc", "-z", "127.0.0.1", "5672"}},
	// One broker that is its own controller, as a test needs no more.
	"kafka": {Image: "apache/kafka:4.1.0", Env: map[string]string{"KAFKA_NODE_ID": "1", "KAFKA_PROCESS_ROLES": "broker,controller", "KAFKA_LISTENERS": "PLAINTEXT://:9092,CONTROLLER://:9093", "KAFKA_ADVERTISED_LISTENERS": "PLAINTEXT://kafka:9092", "KAFKA_CONTROLLER_LISTENER_NAMES": "CONTROLLER", "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP": "CONTROLLER:PLAINTEXT,PLAINTEXT:PLAINTEXT", "KAFKA_CONTROLLER_QUORUM_VOTERS": "1@localhost:9093", "KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR": "1", "KAFKA_TRANSACTION_STATE_LOG_REPLICATION_FACTOR": "1", "KAFKA_TRANSACTION_STATE_LOG_MIN_ISR": "1", "KAFKA_GROUP_INITIAL_REBALANCE_DELAY_MS": "0"}, Port: 9092,
		Ready: []string{"/opt/kafka/bin/kafka-broker-api-versions.sh", "--bootstrap-server", "127.0.0.1:9092"}},
	"nats": {Image: "nats:2-alpine", Port: 4222,
		Ready: []string{"sh", "-c", "nc -w 1 127.0.0.1 4222 </dev/null | grep -q INFO"}},
	// Any answer will do: with security on it is a refusal.
	"elasticsearch": {Image: "elasticsearch:9.1.0", Env: map[string]string{"discovery.type": "single-node", "xpack.security.enabled": "false"}, Port: 9200,
		Ready: []string{"sh", "-c", "curl -s -o /dev/null http://127.0.0.1:9200/ || curl -sk -o /dev/null https://127.0.0.1:9200/"}},
	"opensearch": {Image: "opensearchproject/opensearch:3", Env: map[string]string{"discovery.type": "single-node", "DISABLE_SECURITY_PLUGIN": "true", "DISABLE_INSTALL_DEMO_CONFIG": "true"}, Port: 9200,
		Ready: []string{"curl", "-s", "-o", "/dev/null", "http://127.0.0.1:9200/"}},
	"meilisearch": {Image: "getmeili/meilisearch:v1.22", Env: map[string]string{"MEILI_NO_ANALYTICS": "true"}, Port: 7700,
		Ready: []string{"curl", "-sf", "-o", "/dev/null", "http://127.0.0.1:7700/health"}},
	"qdrant": {Image: "qdrant/qdrant:v1.15.4", Env: map[string]string{"QDRANT__TELEMETRY_DISABLED": "true"}, Port: 6333,
		Ready: []string{"bash", "-c", "exec 3<>/dev/tcp/127.0.0.1/6333"}},
	// Catches mail: port 1025 takes it, and 8025 shows it.
	"mailpit": {Image: "axllent/mailpit:v1.27", Port: 1025,
		Ready: []string{"/mailpit", "readyz"}},
	// Stands in for Amazon's services, S3 among them, without an account.
	"moto": {Image: "motoserver/moto:5.1.0", Port: 5000,
		Ready: []string{"python3", "-c", "import urllib.request as u; u.urlopen('http://127.0.0.1:5000/moto-api/')"}},
	// Stands in for Amazon's SQS. It names its queues by the host it is told, localhost if none.
	"elasticmq": {Image: "softwaremill/elasticmq-native:1.7.1", Command: []string{"-Dnode-address.host=elasticmq"}, Port: 9324,
		Ready: []string{"wget", "-q", "-O", "/dev/null", "http://127.0.0.1:9324/health"}},
	// Stands in for Azure's storage: blobs, then queues at 10001 and tables at 10002. A client
	// newer than it would be refused without the first option.
	"azurite": {Image: "mcr.microsoft.com/azure-storage/azurite:3.38.0", Command: []string{"azurite", "--skipApiVersionCheck", "-l", "/data", "--blobHost", "0.0.0.0", "--queueHost", "0.0.0.0", "--tableHost", "0.0.0.0"}, Port: 10000,
		Ready: []string{"sh", "-c", "nc -z 127.0.0.1 10000 && nc -z 127.0.0.1 10001 && nc -z 127.0.0.1 10002"}},
	// Without a file that says so, it answers its own container only.
	"mosquitto": {Image: "eclipse-mosquitto:2.1-alpine", Command: []string{"mosquitto", "-c", "/mosquitto-no-auth.conf"}, Port: 1883,
		Ready: []string{"mosquitto_sub", "-h", "127.0.0.1", "-t", "$SYS/broker/version", "-C", "1", "-W", "2"}},
	"typesense": {Image: "typesense/typesense:30.2", Env: map[string]string{"TYPESENSE_API_KEY": "$PROBACI_SERVICE_PASSWORD", "TYPESENSE_DATA_DIR": "/tmp"}, Port: 8108,
		Ready: httpProbe(8108, "/health", "true")},
	"chroma": {Image: "chromadb/chroma:1.5.9", Port: 8000,
		Ready: httpProbe(8000, "/api/v2/heartbeat", "heartbeat")},
	// Its development server, with the administrator admin; port 9000 says how it is.
	"keycloak": {Image: "quay.io/keycloak/keycloak:26.8", Command: []string{"start-dev"}, Env: map[string]string{"KC_BOOTSTRAP_ADMIN_USERNAME": "admin", "KC_BOOTSTRAP_ADMIN_PASSWORD": "$PROBACI_SERVICE_PASSWORD", "KC_HEALTH_ENABLED": "true"}, Port: 8080,
		Ready: httpProbe(9000, "/health/ready", "UP")},
	// Speaks as Vault does. In memory, open from the start, with the password as its root token.
	"openbao": {Image: "openbao/openbao:2.7", Env: map[string]string{"BAO_DEV_ROOT_TOKEN_ID": "$PROBACI_SERVICE_PASSWORD", "BAO_DEV_LISTEN_ADDRESS": "0.0.0.0:8200"}, Port: 8200,
		Ready: []string{"wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8200/v1/sys/health"}},
}
