package provider

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/openeverest/provider-peat/definition"
)

func TestNewDatabase(t *testing.T) {
	t.Parallel()

	db, err := newDatabase("orders", "shop", corev1alpha1.ComponentSpec{
		Version: "19",
	}, definition.Parameters{})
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

	_, err := newDatabase("orders", "shop", corev1alpha1.ComponentSpec{
		Version: "17",
	}, definition.Parameters{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported")
}

func TestNewDatabaseBranch(t *testing.T) {
	t.Parallel()

	db, err := newDatabase("orders-dev", "shop", corev1alpha1.ComponentSpec{
		Version: "19",
	}, definition.Parameters{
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

func TestNewDatabaseComputePolicy(t *testing.T) {
	t.Parallel()

	db, err := newDatabase("orders", "shop", corev1alpha1.ComponentSpec{
		Version: "19",
		Resources: &corev1.ResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceMemory: resource.MustParse("384Mi"),
			},
			Limits: corev1.ResourceList{
				corev1.ResourceMemory: resource.MustParse("768Mi"),
			},
		},
	}, definition.Parameters{IdleAfter: "5m"})
	require.NoError(t, err)

	idleAfter, found, err := unstructured.NestedString(db.Object, "spec", "idleAfter")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "5m", idleAfter)
	request, found, err := unstructured.NestedString(db.Object, "spec", "memory", "request")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "384Mi", request)
	limit, found, err := unstructured.NestedString(db.Object, "spec", "memory", "limit")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "768Mi", limit)
}

func TestReadParameters(t *testing.T) {
	t.Parallel()

	parameters, err := readParameters(&runtime.RawExtension{
		Raw: []byte(`{"parent":"orders","at":"0/16B6C50","idleAfter":"5m"}`),
	})
	require.NoError(t, err)
	assert.Equal(t, definition.Parameters{
		Parent:    "orders",
		At:        "0/16B6C50",
		IdleAfter: "5m",
	}, parameters)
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
			"awake":              false,
			"pgVersion":          int64(19),
			"memory": map[string]any{
				"request": "512Mi",
				"limit":   "1Gi",
			},
			"resize": "waiting for room on a machine",
			"move": map[string]any{
				"state":   "comparing",
				"message": "comparing row counts",
			},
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
		Awake:              boolPointer(false),
		PGVersion:          19,
		Memory: peatMemoryStatus{
			Request: "512Mi",
			Limit:   "1Gi",
		},
		Resize: "waiting for room on a machine",
		Move: peatMoveStatus{
			State:   "comparing",
			Message: "comparing row counts",
		},
	}, status)
}

func TestReadyWithPeatStatus(t *testing.T) {
	t.Parallel()

	status := readyWithPeatStatus(controller.ConnectionDetails{
		Type: "postgresql",
		AdditionalProperties: map[string]string{
			"database": "app",
		},
	}, peatDatabaseStatus{
		Awake:     boolPointer(false),
		PGVersion: 19,
		Memory: peatMemoryStatus{
			Request: "512Mi",
			Limit:   "1Gi",
		},
		Resize: "waiting for room on a machine",
	})

	assert.True(t, status.Converged)
	assert.Equal(t, controller.Available, status.Available)
	assert.Equal(t, "PEAT database is asleep; the next client connection will wake it", status.Message)
	assert.Equal(t, []controller.ComponentReplicas{{
		Component: "engine",
		Desired:   0,
	}}, status.DesiredReplicas)
	require.Len(t, status.Operations, 1)
	assert.Equal(t, corev1alpha1.ConditionStorageResizing, status.Operations[0].Type)
	assert.Equal(t, "PeatComputeResizing", status.Operations[0].Reason)
	assert.Equal(t, "false", status.ConnectionDetails.AdditionalProperties["awake"])
	assert.Equal(t, "19", status.ConnectionDetails.AdditionalProperties["pgVersion"])
	assert.Equal(t, "512Mi", status.ConnectionDetails.AdditionalProperties["memory.request"])
	assert.Equal(t, "1Gi", status.ConnectionDetails.AdditionalProperties["memory.limit"])
}

func TestConnectionObjectRequests(t *testing.T) {
	t.Parallel()

	objects := []client.Object{
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{
			Namespace: "shop",
			OwnerReferences: []metav1.OwnerReference{
				{APIVersion: databaseGVK.GroupVersion().String(), Kind: databaseGVK.Kind, Name: "orders"},
				{APIVersion: databaseGVK.GroupVersion().String(), Kind: databaseGVK.Kind, Name: "orders"},
				{APIVersion: "core.openeverest.io/v1alpha1", Kind: "Instance", Name: "orders"},
			},
		}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
			Namespace: "shop",
			OwnerReferences: []metav1.OwnerReference{
				{APIVersion: databaseGVK.GroupVersion().String(), Kind: databaseGVK.Kind, Name: "orders"},
				{APIVersion: databaseGVK.GroupVersion().String(), Kind: databaseGVK.Kind, Name: "orders-dev"},
			},
		}},
	}

	requests := connectionObjectRequests(context.Background(), objects[0])
	require.Len(t, requests, 1)
	assert.Equal(t, types.NamespacedName{Namespace: "shop", Name: "orders"}, requests[0].NamespacedName)

	requests = connectionObjectRequests(context.Background(), objects[1].(*corev1.ConfigMap))
	require.Len(t, requests, 2)
	assert.ElementsMatch(t, []types.NamespacedName{
		{Namespace: "shop", Name: "orders"},
		{Namespace: "shop", Name: "orders-dev"},
	}, []types.NamespacedName{
		requests[0].NamespacedName,
		requests[1].NamespacedName,
	})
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

func boolPointer(value bool) *bool {
	return &value
}
