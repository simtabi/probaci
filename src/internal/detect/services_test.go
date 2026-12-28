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
		"image: softwaremill/elasticmq-native\nimage: mcr.microsoft.com/azure-storage/azurite": {"azurite", "elasticmq"},
		"image: eclipse-mosquitto:2\ntypesense-js\nchromadb":                                   {"chroma", "mosquitto", "typesense"},
		"image: quay.io/keycloak/keycloak:26\nimage: openbao/openbao":                          {"keycloak", "openbao"},
		"image: mcr.microsoft.com/mssql/server:2022-latest\nimage: amazon/dynamodb-local":      {"dynamodb", "mssql"},
		"tedious\n@aws-sdk/client-dynamodb":                                                    nil,
		"keycloak-js\nmqtt":                                                                    nil,
	} {
		if got := servicesIn(Tree{Root: t.TempDir()}, "", text); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}
