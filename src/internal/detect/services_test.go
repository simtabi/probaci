package detect

import (
	"slices"
	"testing"
)

func TestServicesAProjectUses(t *testing.T) {
	t.Parallel()
	for text, want := range map[string][]string{
		"pgvector\npsycopg":                           {"pgvector"},
		"image: mariadb:11\nmysql2":                   {"mariadb"},
		"mysql2\nioredis":                             {"mysql", "redis"},
		"valkey-glide\nredis":                         {"valkey"},
		"opensearch-py":                               {"opensearch"},
		"confluent-kafka\nneo4j\nqdrant":              {"kafka", "neo4j", "qdrant"},
		"MEMCACHED_HOST=127.0.0.1\nMAIL_HOST=mailpit": nil,
		"image: memcached:1.6":                        {"memcached"},
	} {
		if got := servicesIn(Tree{Root: t.TempDir()}, "", text); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}
