package provider

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backupv1alpha1 "github.com/openeverest/openeverest/api/v2/backup/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/api/v2/core/v1alpha1"
	"github.com/openeverest/openeverest/provider-runtime/v2/controller"

	"github.com/openeverest/provider-peat/definition"
	"github.com/openeverest/provider-peat/internal/common"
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
	pooled, found, err := unstructured.NestedBool(db.Object, "spec", "pooled")
	require.NoError(t, err)
	assert.True(t, found)
	assert.False(t, pooled)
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

func TestNewDatabaseReplica(t *testing.T) {
	t.Parallel()

	db, err := newDatabase("orders-ro", "shop", corev1alpha1.ComponentSpec{
		Version: "19",
	}, definition.Parameters{ReplicaOf: "orders"})
	require.NoError(t, err)

	replicaOf, found, err := unstructured.NestedString(db.Object, "spec", "replicaOf")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "orders", replicaOf)
	_, found, err = unstructured.NestedString(db.Object, "spec", "parent")
	require.NoError(t, err)
	assert.False(t, found)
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
	}, definition.Parameters{
		IdleAfter:         "5m",
		Closed:            true,
		Pooled:            true,
		Stop:              "maintenance-1",
		KeepOldFor:        "1d",
		MoveVerify:        "full",
		RehearseMove:      "19@trial-1",
		RetryMove:         "retry-1",
		MoveBack:          "back-1",
		Rollover:          "rollover-1",
		RolloverAutomatic: boolPointer(false),
		AutoscaleMin:      "256Mi",
		AutoscaleMax:      "512Mi",
		Reset:             "reset-1",
	})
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
	closed, found, err := unstructured.NestedBool(db.Object, "spec", "closed")
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, closed)
	pooled, found, err := unstructured.NestedBool(db.Object, "spec", "pooled")
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, pooled)
	stop, found, err := unstructured.NestedString(db.Object, "spec", "requests", "stop")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "maintenance-1", stop)
	keepOldFor, found, err := unstructured.NestedString(db.Object, "spec", "keepOldFor")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "1d", keepOldFor)
	moveVerify, found, err := unstructured.NestedString(db.Object, "spec", "moveVerify")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "full", moveVerify)
	rehearse, found, err := unstructured.NestedString(db.Object, "spec", "requests", "rehearseMove")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "19@trial-1", rehearse)
	retry, found, err := unstructured.NestedString(db.Object, "spec", "requests", "retryMove")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "retry-1", retry)
	moveBack, found, err := unstructured.NestedString(db.Object, "spec", "requests", "moveBack")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "back-1", moveBack)
	rollover, found, err := unstructured.NestedString(db.Object, "spec", "requests", "rollover")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "rollover-1", rollover)
	automatic, found, err := unstructured.NestedBool(db.Object, "spec", "rollover", "automatic")
	require.NoError(t, err)
	require.True(t, found)
	assert.False(t, automatic)
	autoscaleMin, found, err := unstructured.NestedString(db.Object, "spec", "autoscale", "min")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "256Mi", autoscaleMin)
	autoscaleMax, found, err := unstructured.NestedString(db.Object, "spec", "autoscale", "max")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "512Mi", autoscaleMax)
	reset, found, err := unstructured.NestedString(db.Object, "spec", "requests", "reset")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "reset-1", reset)
}

func TestNewDatabaseRestore(t *testing.T) {
	t.Parallel()

	db, err := newDatabase("orders", "shop", corev1alpha1.ComponentSpec{
		Version: "19",
	}, definition.Parameters{
		Restore: &definition.RestoreRequest{
			ID:         "restore-1",
			Source:     "orders",
			At:         "2026-12-18T08:00:00Z",
			PreserveAs: "orders-before",
		},
	})
	require.NoError(t, err)

	restore, found, err := unstructured.NestedMap(db.Object, "spec", "requests", "restore")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "restore-1", restore["id"])
	assert.Equal(t, "orders", restore["source"])
	assert.Equal(t, "2026-12-18T08:00:00Z", restore["at"])
	assert.Equal(t, "orders-before", restore["preserveAs"])
}

func TestReadParameters(t *testing.T) {
	t.Parallel()

	parameters, err := readParameters(&runtime.RawExtension{
		Raw: []byte(`{"parent":"orders","at":"0/16B6C50","replicaOf":"orders-primary","idleAfter":"5m","closed":true,"pooled":true,"stop":"maintenance-1","keepOldFor":"1d","moveVerify":"full","rehearseMove":"19@trial-1","retryMove":"retry-1","moveBack":"back-1","rollover":"rollover-1","rolloverAutomatic":false,"autoscaleMin":"256Mi","autoscaleMax":"512Mi","reset":"reset-1","restore":{"id":"restore-1","source":"orders","at":"2026-12-18T08:00:00Z","preserveAs":"orders-before"}}`),
	})
	require.NoError(t, err)
	assert.Equal(t, definition.Parameters{
		Parent:            "orders",
		At:                "0/16B6C50",
		ReplicaOf:         "orders-primary",
		IdleAfter:         "5m",
		Closed:            true,
		Pooled:            true,
		Stop:              "maintenance-1",
		KeepOldFor:        "1d",
		MoveVerify:        "full",
		RehearseMove:      "19@trial-1",
		RetryMove:         "retry-1",
		MoveBack:          "back-1",
		Rollover:          "rollover-1",
		RolloverAutomatic: boolPointer(false),
		AutoscaleMin:      "256Mi",
		AutoscaleMax:      "512Mi",
		Reset:             "reset-1",
		Restore: &definition.RestoreRequest{
			ID:         "restore-1",
			Source:     "orders",
			At:         "2026-12-18T08:00:00Z",
			PreserveAs: "orders-before",
		},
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
			"scaled": "grew from 256Mi to 512Mi",
			"step": map[string]any{
				"bottom":         "0",
				"top":            "1Gi",
				"sharedBuffers":  "128Mi",
				"maxConnections": int64(100),
				"cache":          "512Mi",
				"request":        "768Mi",
				"because":        "autoscale minimum",
				"at":             "2026-12-17T18:00:00Z",
			},
			"record": map[string]any{
				"mode":   "replica",
				"parent": "orders",
			},
			"stopping": "2026-12-16T17:00:00Z",
			"answered": map[string]any{
				"stop":     "maintenance-1",
				"rollover": "rollover-1",
				"reset":    "reset-1",
				"restore":  "restore-1",
			},
			"rollover": map[string]any{
				"id":          "roll-123",
				"kind":        "command",
				"why":         "requested",
				"phase":       "switching",
				"message":     "promoting standby",
				"gapMs":       int64(3200),
				"sessionsCut": int64(2),
			},
			"repoint": map[string]any{
				"kind":         "restore",
				"request":      "restore-1",
				"state":        "done",
				"source":       "orders",
				"at":           "2026-12-18T08:00:00Z",
				"fromTimeline": "old-timeline",
				"toTimeline":   "new-timeline",
				"lsn":          "0/ABC",
				"preservedAs":  "orders-before",
				"message":      "restored",
			},
			"move": map[string]any{
				"state":     "comparing",
				"message":   "comparing row counts",
				"from":      int64(18),
				"to":        int64(19),
				"verify":    "full",
				"rehearsal": true,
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
		Scaled: "grew from 256Mi to 512Mi",
		Step: peatStepStatus{
			Bottom:         "0",
			Top:            "1Gi",
			SharedBuffers:  "128Mi",
			MaxConnections: 100,
			Cache:          "512Mi",
			Request:        "768Mi",
			Because:        "autoscale minimum",
			At:             "2026-12-17T18:00:00Z",
		},
		Move: peatMoveStatus{
			State:     "comparing",
			Message:   "comparing row counts",
			From:      18,
			To:        19,
			Verify:    "full",
			Rehearsal: boolPointer(true),
		},
		AnsweredStop:     "maintenance-1",
		AnsweredRollover: "rollover-1",
		AnsweredReset:    "reset-1",
		AnsweredRestore:  "restore-1",
		Rollover: peatRolloverStatus{
			ID:          "roll-123",
			Kind:        "command",
			Why:         "requested",
			State:       "switching",
			Message:     "promoting standby",
			GapMs:       3200,
			SessionsCut: 2,
		},
		Repoint: peatRepointStatus{
			Kind:         "restore",
			Request:      "restore-1",
			State:        "done",
			Source:       "orders",
			At:           "2026-12-18T08:00:00Z",
			FromTimeline: "old-timeline",
			ToTimeline:   "new-timeline",
			LSN:          "0/ABC",
			PreservedAs:  "orders-before",
			Message:      "restored",
		},
		Stopping:     "2026-12-16T17:00:00Z",
		Mode:         "replica",
		RecordParent: "orders",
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
		Scaled: "grew from 256Mi to 512Mi",
		Step: peatStepStatus{
			Top:            "1Gi",
			SharedBuffers:  "128Mi",
			MaxConnections: 100,
			Request:        "768Mi",
			Because:        "autoscale minimum",
		},
		Mode:         "replica",
		RecordParent: "orders",
	})

	assert.True(t, status.Converged)
	assert.Equal(t, controller.Available, status.Available)
	assert.Equal(t, "PEAT database is asleep; the next client connection will wake it; "+
		"compute memory change pending: waiting for room on a machine", status.Message)
	assert.Equal(t, []controller.ComponentReplicas{{
		Component: "engine",
		Desired:   0,
	}}, status.DesiredReplicas)
	assert.Empty(t, status.Operations)
	assert.Equal(t, "false", status.ConnectionDetails.AdditionalProperties["awake"])
	assert.Equal(t, "19", status.ConnectionDetails.AdditionalProperties["pgVersion"])
	assert.Equal(t, "512Mi", status.ConnectionDetails.AdditionalProperties["memory.request"])
	assert.Equal(t, "1Gi", status.ConnectionDetails.AdditionalProperties["memory.limit"])
	assert.Equal(t, "replica", status.ConnectionDetails.AdditionalProperties["mode"])
	assert.Equal(t, "true", status.ConnectionDetails.AdditionalProperties["readOnly"])
	assert.Equal(t, "orders", status.ConnectionDetails.AdditionalProperties["replicaOf"])
	assert.Equal(t, "grew from 256Mi to 512Mi", status.ConnectionDetails.AdditionalProperties["scaled"])
	assert.Equal(t, "1Gi", status.ConnectionDetails.AdditionalProperties["step.top"])
	assert.Equal(t, "128Mi", status.ConnectionDetails.AdditionalProperties["step.sharedBuffers"])
	assert.Equal(t, "100", status.ConnectionDetails.AdditionalProperties["step.maxConnections"])
	assert.Equal(t, "autoscale minimum", status.ConnectionDetails.AdditionalProperties["step.because"])
}

func TestReadyWithActiveMove(t *testing.T) {
	t.Parallel()

	status := readyWithPeatStatus(controller.ConnectionDetails{
		AdditionalProperties: map[string]string{},
	}, peatDatabaseStatus{
		Awake: boolPointer(true),
		Move: peatMoveStatus{
			State:     "copying",
			Message:   "copying to PostgreSQL 19",
			From:      18,
			To:        19,
			Verify:    "full",
			Rehearsal: boolPointer(true),
		},
	})

	assert.True(t, status.Converged)
	require.Len(t, status.Operations, 1)
	assert.Equal(t, corev1alpha1.ConditionUpgrading, status.Operations[0].Type)
	assert.Equal(t, "18", status.ConnectionDetails.AdditionalProperties["move.from"])
	assert.Equal(t, "19", status.ConnectionDetails.AdditionalProperties["move.to"])
	assert.Equal(t, "full", status.ConnectionDetails.AdditionalProperties["move.verify"])
	assert.Equal(t, "true", status.ConnectionDetails.AdditionalProperties["move.rehearsal"])
}

func TestReadyWithActiveRollover(t *testing.T) {
	t.Parallel()

	status := readyWithPeatStatus(controller.ConnectionDetails{
		AdditionalProperties: map[string]string{},
	}, peatDatabaseStatus{
		Awake: boolPointer(true),
		Rollover: peatRolloverStatus{
			ID:          "roll-123",
			Kind:        "command",
			Why:         "requested",
			State:       "switching",
			Message:     "promoting standby",
			GapMs:       3200,
			SessionsCut: 2,
		},
	})

	require.Len(t, status.Operations, 1)
	assert.Equal(t, corev1alpha1.ConditionUpgrading, status.Operations[0].Type)
	assert.Equal(t, "PeatRollover", status.Operations[0].Reason)
	assert.Equal(t, "roll-123", status.ConnectionDetails.AdditionalProperties["rollover.id"])
	assert.Equal(t, "switching", status.ConnectionDetails.AdditionalProperties["rollover.state"])
	assert.Equal(t, "3200", status.ConnectionDetails.AdditionalProperties["rollover.gapMs"])
	assert.Equal(t, "2", status.ConnectionDetails.AdditionalProperties["rollover.sessionsCut"])
}

func TestReadyWithFailedRepoint(t *testing.T) {
	t.Parallel()

	status := readyWithPeatStatus(controller.ConnectionDetails{
		AdditionalProperties: map[string]string{},
	}, peatDatabaseStatus{
		Awake: boolPointer(true),
		Repoint: peatRepointStatus{
			Kind:        "restore",
			Request:     "restore-2",
			State:       "recoverable-failure",
			Message:     "replacement timeline could not be made",
			PreservedAs: "orders-before",
		},
	})

	require.Len(t, status.Problems, 1)
	assert.Equal(t, "PeatRepointFailed", status.Problems[0].Reason)
	assert.Equal(t, "recoverable-failure", status.ConnectionDetails.AdditionalProperties["repoint.state"])
	assert.Equal(t, "orders-before", status.ConnectionDetails.AdditionalProperties["repoint.preservedAs"])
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

func TestStopProgressStatus(t *testing.T) {
	t.Parallel()

	awake := true
	status, pending := stopProgressStatus("maintenance-2", peatDatabaseStatus{
		Awake:        &awake,
		AnsweredStop: "maintenance-1",
	})
	require.True(t, pending)
	assert.False(t, status.Converged)
	assert.Equal(t, `waiting for PEAT stop request "maintenance-2" to be acknowledged`, status.Message)

	status, pending = stopProgressStatus("maintenance-2", peatDatabaseStatus{
		Awake:        &awake,
		AnsweredStop: "maintenance-2",
		Stopping:     "2026-12-16T17:00:00Z",
	})
	require.True(t, pending)
	assert.Equal(t, "PEAT is stopping the database compute", status.Message)

	_, pending = stopProgressStatus("maintenance-2", peatDatabaseStatus{
		AnsweredStop: "maintenance-2",
	})
	assert.False(t, pending)
}

func TestRolloverProgressStatus(t *testing.T) {
	t.Parallel()

	status, pending := rolloverProgressStatus("rollover-2", peatDatabaseStatus{
		AnsweredRollover: "rollover-1",
	})
	require.True(t, pending)
	assert.False(t, status.Converged)
	assert.Equal(t, `waiting for PEAT rollover request "rollover-2" to be acknowledged`, status.Message)

	_, pending = rolloverProgressStatus("rollover-2", peatDatabaseStatus{
		AnsweredRollover: "rollover-2",
	})
	assert.False(t, pending)
}

func TestRepointProgressStatus(t *testing.T) {
	t.Parallel()

	parameters := definition.Parameters{
		Restore: &definition.RestoreRequest{
			ID:     "restore-2",
			Source: "orders",
			At:     "2026-12-18T08:00:00Z",
		},
	}
	status, pending := repointProgressStatus(parameters, peatDatabaseStatus{
		AnsweredRestore: "restore-1",
	})
	require.True(t, pending)
	assert.False(t, status.Converged)
	assert.Equal(t, `waiting for PEAT restore request "restore-2" to be acknowledged`, status.Message)

	_, pending = repointProgressStatus(parameters, peatDatabaseStatus{
		AnsweredRestore: "restore-2",
	})
	assert.False(t, pending)
}

func TestConnectionDetailsFromSecret(t *testing.T) {
	t.Parallel()

	details, err := connectionDetailsFromSecret(&corev1.Secret{
		Data: map[string][]byte{
			"username":          []byte("app"),
			"password":          []byte("secret"),
			"dbname":            []byte("app"),
			"host":              []byte("db.example.test"),
			"serviceHost":       []byte("orders.peat-db.svc"),
			"port":              []byte("5432"),
			"url":               []byte("postgres://app:secret@orders.peat-db.svc/app?connect_timeout=10"),
			"pooledHost":        []byte("orders-pooled.example.test"),
			"pooledServiceHost": []byte("orders-pooled.peat-db.svc"),
			"pooledUrl":         []byte("postgres://app:secret@orders-pooled.example.test/app?sslmode=require"),
		},
	}, true)
	require.NoError(t, err)

	assert.Equal(t, "postgresql", details.Type)
	assert.Equal(t, "orders.peat-db.svc", details.Host)
	assert.Equal(t, "5432", details.Port)
	assert.Equal(t, "app", details.Username)
	assert.Equal(t, "secret", details.Password)
	assert.Equal(t, "postgres://app:secret@orders.peat-db.svc/app?connect_timeout=10&sslmode=verify-full", details.URI)
	assert.Equal(t, "app", details.AdditionalProperties["database"])
	assert.Equal(t, "true", details.AdditionalProperties["capabilities.repoint"])
	assert.Equal(t, "orders-pooled.example.test", details.AdditionalProperties["pooledHost"])
	assert.Equal(t, "orders-pooled.peat-db.svc", details.AdditionalProperties["pooledServiceHost"])
	assert.Equal(t, "postgres://app:secret@orders-pooled.example.test/app?sslmode=verify-full", details.AdditionalProperties["pooledUrl"])
}

func TestConnectionDetailsRejectIncompleteOrInsecureSecret(t *testing.T) {
	t.Parallel()

	secret := &corev1.Secret{Data: map[string][]byte{
		"username":    []byte("app"),
		"password":    []byte("secret"),
		"dbname":      []byte("app"),
		"host":        []byte("orders.peat-db.svc"),
		"serviceHost": []byte("orders.peat-db.svc"),
		"port":        []byte("5432"),
	}}
	_, err := connectionDetailsFromSecret(secret, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing url")

	secret.Data["url"] = []byte("https://orders.peat-db.svc/app")
	_, err = connectionDetailsFromSecret(secret, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "postgres")

	secret.Data["url"] = []byte("postgres://app:super-secret@orders.peat-db.svc/%zz")
	_, err = connectionDetailsFromSecret(secret, false)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "super-secret")

	secret.Data["url"] = []byte("postgres://orders.peat-db.svc/app")
	secret.Data["pooledHost"] = []byte("orders-pooled.peat-db.svc")
	secret.Data["pooledServiceHost"] = []byte("orders-pooled.peat-db.svc")
	secret.Data["pooledUrl"] = []byte("https://orders-pooled.peat-db.svc/app")
	_, err = connectionDetailsFromSecret(secret, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pooled URL")
}

func testContext(t *testing.T, in *corev1alpha1.Instance, objects ...client.Object) (*controller.Context, client.Client) {
	t.Helper()

	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, corev1alpha1.AddToScheme(scheme))
	require.NoError(t, registerDatabaseTypes(scheme))
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(append(objects, in)...).Build()
	return controller.NewContext(context.Background(), cl, in, common.ProviderName), cl
}

func testInstance() *corev1alpha1.Instance {
	return &corev1alpha1.Instance{
		ObjectMeta: metav1.ObjectMeta{Name: "orders", Namespace: "apps", UID: "orders-uid"},
		Spec: corev1alpha1.InstanceSpec{
			Components: map[string]corev1alpha1.ComponentSpec{
				common.ComponentEngine: {Version: "18"},
			},
		},
	}
}

func testDatabase() *unstructured.Unstructured {
	db := &unstructured.Unstructured{}
	db.SetGroupVersionKind(databaseGVK)
	db.SetName("orders")
	db.SetNamespace("apps")
	return db
}

func TestSyncDataSource(t *testing.T) {
	t.Parallel()

	t.Run("new Instance gets no empty database", func(t *testing.T) {
		t.Parallel()

		in := testInstance()
		in.Spec.DataSource = &backupv1alpha1.DataSource{}
		c, cl := testContext(t, in)

		dse := controller.AsDataSourceConfigError(New().Sync(c))
		require.NotNil(t, dse)
		assert.Equal(t, "DataSourceUnsupported", dse.Reason)

		err := cl.Get(context.Background(), client.ObjectKey{Namespace: "apps", Name: "orders"}, testDatabase())
		assert.True(t, apierrors.IsNotFound(err), "got %v", err)
	})

	t.Run("existing database keeps reconciling", func(t *testing.T) {
		t.Parallel()

		in := testInstance()
		in.Spec.DataSource = &backupv1alpha1.DataSource{}
		// An earlier Sync created the database, so the Instance controls it.
		existing := testDatabase()
		existing.SetOwnerReferences([]metav1.OwnerReference{*metav1.NewControllerRef(in, corev1alpha1.GroupVersion.WithKind("Instance"))})
		c, cl := testContext(t, in, existing)

		require.NoError(t, New().Sync(c))

		db := testDatabase()
		require.NoError(t, cl.Get(context.Background(), client.ObjectKeyFromObject(db), db))
		version, _, err := unstructured.NestedInt64(db.Object, "spec", "pgVersion")
		require.NoError(t, err)
		assert.Equal(t, int64(18), version)
	})
}

func TestReadyStatusWithoutPooledDetails(t *testing.T) {
	t.Parallel()

	in := testInstance()
	in.Spec.Parameters = &runtime.RawExtension{Raw: []byte(`{"pooled":true}`)}
	now := time.Now()
	c, _ := testContext(t, in,
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "orders-login", Namespace: "apps"},
			Data: map[string][]byte{
				"username": []byte("app"),
				"password": []byte("secret"),
				"dbname":   []byte("app"),
				"host":     []byte("orders.peat-db.svc"),
				"port":     []byte("5432"),
				"url":      []byte("postgres://app:secret@orders.peat-db.svc/app"),
			},
		},
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "orders-ca", Namespace: "apps"},
			Data:       map[string]string{"ca.crt": string(testCAPEM(t, now.Add(-time.Hour), now.Add(time.Hour)))},
		},
	)

	status, err := New().readyStatus(c, peatDatabaseStatus{CAConfigMap: "orders-ca"})
	require.NoError(t, err)
	assert.Equal(t, controller.Available, status.Available)
	assert.Equal(t, "orders.peat-db.svc", status.ConnectionDetails.Host)
	require.Len(t, status.Problems, 1)
	assert.Equal(t, "PeatPooledConnectionUnavailable", status.Problems[0].Reason)
}

func TestValidateCAPEM(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	valid := testCAPEM(t, now.Add(-time.Hour), now.Add(time.Hour))
	require.NoError(t, validateCAPEM(valid, now))
	require.NoError(t, validateCAPEM(append(valid, []byte("\n# rotated by PEAT\n")...), now))

	expired := testCAPEM(t, now.Add(-2*time.Hour), now.Add(-time.Hour))
	err := validateCAPEM(expired, now)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "valid now")

	err = validateCAPEM([]byte("not-a-certificate"), now)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no certificate")
}

func testCAPEM(t *testing.T, notBefore, notAfter time.Time) []byte {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "PEAT test CA"},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func boolPointer(value bool) *bool {
	return &value
}
