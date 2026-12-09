package provider

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openeverest/provider-peat/definition"
)

func TestNewDatabase(t *testing.T) {
	t.Parallel()

	db, err := newDatabase("orders", "shop", "19", definition.Parameters{})
	require.NoError(t, err)

	assert.Equal(t, databaseGVK, db.GroupVersionKind())
	assert.Equal(t, "orders", db.GetName())
	assert.Equal(t, "shop", db.GetNamespace())
	version, found, err := unstructured.NestedInt64(db.Object, "spec", "pgVersion")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, int64(19), version)
}

func TestNewDatabaseRejectsUnsupportedVersion(t *testing.T) {
	t.Parallel()

	_, err := newDatabase("orders", "shop", "17", definition.Parameters{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported")
}

func TestNewDatabaseBranch(t *testing.T) {
	t.Parallel()

	db, err := newDatabase("orders-dev", "shop", "19", definition.Parameters{
		Parent: "orders",
		At:     "2026-12-09T13:00:00Z",
	})
	require.NoError(t, err)

	parent, found, err := unstructured.NestedString(db.Object, "spec", "parent")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "orders", parent)
	at, found, err := unstructured.NestedString(db.Object, "spec", "at")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "2026-12-09T13:00:00Z", at)
}

func TestReadParameters(t *testing.T) {
	t.Parallel()

	parameters, err := readParameters(&runtime.RawExtension{
		Raw: []byte(`{"parent":"orders","at":"0/16B6C50"}`),
	})
	require.NoError(t, err)
	assert.Equal(t, definition.Parameters{Parent: "orders", At: "0/16B6C50"}, parameters)
}

func TestReadDatabaseStatus(t *testing.T) {
	t.Parallel()

	db := &unstructured.Unstructured{Object: map[string]any{
		"status": map[string]any{
			"phase":              "Ready",
			"message":            "accepting connections",
			"loginSecret":        "orders-login",
			"caConfigMap":        "peat-ca",
			"observedGeneration": int64(3),
		},
	}}

	status, err := readDatabaseStatus(db)
	require.NoError(t, err)
	assert.Equal(t, peatDatabaseStatus{
		Phase:              "Ready",
		Message:            "accepting connections",
		LoginSecret:        "orders-login",
		CAConfigMap:        "peat-ca",
		ObservedGeneration: 3,
	}, status)
}

func TestConnectionDetailsFromSecret(t *testing.T) {
	t.Parallel()

	details := connectionDetailsFromSecret(&corev1.Secret{
		Data: map[string][]byte{
			"username":    []byte("app"),
			"password":    []byte("secret"),
			"dbname":      []byte("app"),
			"host":        []byte("db.example.test"),
			"serviceHost": []byte("orders.peat-db.svc"),
			"port":        []byte("5432"),
			"url":         []byte("postgres://app:secret@orders.peat-db.svc/app"),
		},
	})

	assert.Equal(t, "postgresql", details.Type)
	assert.Equal(t, "orders.peat-db.svc", details.Host)
	assert.Equal(t, "5432", details.Port)
	assert.Equal(t, "app", details.Username)
	assert.Equal(t, "secret", details.Password)
	assert.Equal(t, "postgres://app:secret@orders.peat-db.svc/app", details.URI)
	assert.Equal(t, "app", details.AdditionalProperties["database"])
}
