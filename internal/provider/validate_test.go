package provider

import (
	"fmt"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backupv1alpha1 "github.com/openeverest/openeverest/v2/api/backup/v1alpha1"
	commonv1alpha1 "github.com/openeverest/openeverest/v2/api/common/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller/validationtest"
)

// TestValidate runs the checks the runtime runs before every Sync: the
// schemas, supportedFields and catalog this provider publishes, then Validate.
func TestValidate(t *testing.T) {
	t.Parallel()
	v := validationtest.New(t, New(), "../../charts/provider-peat/generated/provider-spec.yaml")

	tests := []struct {
		fixture      string
		wantWarnings []string
		// want lists the field paths of the expected errors.
		want []string
	}{
		{fixture: "testdata/validate/minimal.yaml"},
		{
			fixture: "testdata/validate/at-without-parent.yaml",
			want:    []string{"spec.parameters.parent"},
		},
		{
			fixture: "testdata/validate/ignored-component-fields.yaml",
			want:    nil,
			wantWarnings: []string{
				"spec.components[engine].image",
				"spec.components[engine].storage",
				"spec.components[engine].resources",
				"spec.components[engine].replicas",
				"spec.components[engine].schedulingPolicy",
				"spec.components[engine].service",
			},
		},
		{fixture: "testdata/validate/idle-after.yaml"},
		{
			fixture: "testdata/validate/invalid-idle-after.yaml",
			want:    []string{"spec.parameters.idleAfter"},
		},
		{fixture: "testdata/validate/lifecycle-controls.yaml"},
		{
			fixture: "testdata/validate/empty-stop-token.yaml",
			want:    []string{"spec.parameters.stop"},
		},
		{fixture: "testdata/validate/replica.yaml"},
		{
			fixture: "testdata/validate/replica-self.yaml",
			want:    []string{"spec.parameters.replicaOf"},
		},
		{
			fixture: "testdata/validate/replica-with-parent.yaml",
			want:    []string{"spec.parameters.replicaOf"},
		},
		{fixture: "testdata/validate/move-controls.yaml"},
		{fixture: "testdata/validate/recovery-controls.yaml"},
	}

	for _, tt := range tests {
		t.Run(tt.fixture, func(t *testing.T) {
			t.Parallel()
			res := v.Run(validationtest.Load(t, tt.fixture), nil)

			var got []string
			for _, err := range res.Errors {
				got = append(got, err.Field)
			}
			assert.Equal(t, tt.want, got, "errors: %v", res.Errors)
			assert.ElementsMatch(t, tt.wantWarnings, warningPaths(res.Warnings), "warnings: %v", res.Warnings)
		})
	}
}

func TestValidateRejectsUnsafeVersionMoves(t *testing.T) {
	t.Parallel()

	old := &corev1alpha1.Instance{Spec: corev1alpha1.InstanceSpec{
		Components: map[string]corev1alpha1.ComponentSpec{
			"engine": {Version: "18"},
		},
	}}
	current := old.DeepCopy()
	current.Spec.Components["engine"] = corev1alpha1.ComponentSpec{Version: "17"}

	result := New().Validate(controller.ValidationInput{Instance: current, Old: old})
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "spec.components[engine].version", result.Errors[0].Field)

	current.Spec.Components["engine"] = corev1alpha1.ComponentSpec{Version: "19"}
	old.Spec.Parameters = &runtime.RawExtension{Raw: []byte(`{"replicaOf":"orders"}`)}
	current.Spec.Parameters = &runtime.RawExtension{Raw: []byte(`{"replicaOf":"orders"}`)}
	result = New().Validate(controller.ValidationInput{Instance: current, Old: old})
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "spec.components[engine].version", result.Errors[0].Field)
}

func TestValidateMoveParameters(t *testing.T) {
	t.Parallel()

	instance := &corev1alpha1.Instance{Spec: corev1alpha1.InstanceSpec{
		Components: map[string]corev1alpha1.ComponentSpec{
			"engine": {Version: "18"},
		},
		Parameters: &runtime.RawExtension{Raw: []byte(`{"rehearseMove":"18@again"}`)},
	}}

	result := New().Validate(controller.ValidationInput{Instance: instance})
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "spec.parameters.rehearseMove", result.Errors[0].Field)

	instance.Spec.Parameters = &runtime.RawExtension{Raw: []byte(`{"replicaOf":"orders","moveBack":"back-1"}`)}
	result = New().Validate(controller.ValidationInput{Instance: instance})
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "spec.parameters.moveBack", result.Errors[0].Field)

	instance.Spec.Parameters = &runtime.RawExtension{Raw: []byte(`{"rehearseMove":"19@trial-1"}`)}
	result = New().Validate(controller.ValidationInput{Instance: instance})
	assert.Empty(t, result.Errors)
}

func TestValidateRejectsPoolingForReplica(t *testing.T) {
	t.Parallel()

	instance := &corev1alpha1.Instance{Spec: corev1alpha1.InstanceSpec{
		Parameters: &runtime.RawExtension{Raw: []byte(`{"replicaOf":"orders","pooled":true}`)},
	}}

	result := New().Validate(controller.ValidationInput{Instance: instance})
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "spec.parameters.pooled", result.Errors[0].Field)
}

func TestValidateRejectsCreationSourceTransition(t *testing.T) {
	t.Parallel()

	old := validationtest.Load(t, "testdata/validate/replica.yaml")
	current := old.DeepCopy()
	current.Spec.Parameters = nil

	result := New().Validate(controller.ValidationInput{
		Instance: current,
		Old:      old,
	})
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "spec.parameters.replicaOf", result.Errors[0].Field)
}

func warningPaths(warnings []string) []string {
	paths := make([]string, 0, len(warnings))
	for _, warning := range warnings {
		if path, _, ok := strings.Cut(warning, ":"); ok {
			paths = append(paths, path)
		}
	}
	return paths
}

func TestValidateWarnsForIgnoredFields(t *testing.T) {
	t.Parallel()

	replicas := int32(2)
	instance := &corev1alpha1.Instance{
		Spec: corev1alpha1.InstanceSpec{
			Topology: &corev1alpha1.TopologySpec{Type: "single"},
			Components: map[string]corev1alpha1.ComponentSpec{
				"engine": {
					Type:    "postgresql",
					Version: "19",
					Image:   "example.invalid/postgres:custom",
					Storage: &corev1alpha1.Storage{},
					Resources: &corev1.ResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceCPU: resource.MustParse("250m"),
						},
					},
					Replicas:         &replicas,
					SchedulingPolicy: &commonv1alpha1.SchedulingPolicy{},
					Service:          &corev1alpha1.Service{},
				},
			},
			Backup:        &corev1alpha1.InstanceBackupSpec{},
			DataSource:    &backupv1alpha1.DataSource{},
			UserSecretRef: &commonv1alpha1.SecretRef{Name: "legacy-user"},
			Monitoring:    &corev1alpha1.InstanceMonitoringSpec{},
		},
	}

	result := New().Validate(controller.ValidationInput{Instance: instance})
	require.Empty(t, result.Errors)
	assert.ElementsMatch(t, []string{
		"spec.backup: accepted for backward compatibility but unsupported by provider-peat; the value is ignored",
		"spec.dataSource: unsupported by provider-peat; a new Instance that sets it gets no database. " +
			"Use spec.parameters.parent and spec.parameters.at to branch from an existing database",
		"spec.userSecretRef: accepted for backward compatibility but unsupported by provider-peat; the value is ignored",
		"spec.monitoring: accepted for backward compatibility but unsupported by provider-peat; the value is ignored",
		"spec.components[engine].image: accepted for backward compatibility but unsupported by provider-peat; the value is ignored",
		"spec.components[engine].storage: accepted for backward compatibility but unsupported by provider-peat; the value is ignored",
		"spec.components[engine].resources: accepted for backward compatibility but unsupported by provider-peat; the value is ignored",
		"spec.components[engine].replicas: accepted for backward compatibility but unsupported by provider-peat; the value is ignored",
		"spec.components[engine].schedulingPolicy: accepted for backward compatibility but unsupported by provider-peat; the value is ignored",
		"spec.components[engine].service: accepted for backward compatibility but unsupported by provider-peat; the value is ignored",
	}, result.Warnings)
}

func TestValidateMemoryPolicy(t *testing.T) {
	t.Parallel()

	instance := &corev1alpha1.Instance{
		Spec: corev1alpha1.InstanceSpec{
			Components: map[string]corev1alpha1.ComponentSpec{
				"engine": {
					Resources: &corev1.ResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Limits: corev1.ResourceList{
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
				},
			},
		},
	}

	result := New().Validate(controller.ValidationInput{Instance: instance})
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "spec.components[engine].resources.limits.memory", result.Errors[0].Field)
	assert.Empty(t, result.Warnings)
}

func TestValidateAcceptsMemoryOnlyResources(t *testing.T) {
	t.Parallel()

	instance := &corev1alpha1.Instance{
		Spec: corev1alpha1.InstanceSpec{
			Components: map[string]corev1alpha1.ComponentSpec{
				"engine": {
					Resources: &corev1.ResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceMemory: resource.MustParse("512Mi"),
						},
						Limits: corev1.ResourceList{
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
				},
			},
		},
	}

	result := New().Validate(controller.ValidationInput{Instance: instance})
	assert.Empty(t, result.Errors)
	assert.Empty(t, result.Warnings)
}

func TestValidateAutoscaleBounds(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		min, max  string
		wantField string
	}{
		{name: "missing min", max: "1Gi", wantField: "spec.parameters.autoscaleMin"},
		{name: "missing max", min: "512Mi", wantField: "spec.parameters.autoscaleMax"},
		{name: "invalid min", min: "not-memory", max: "1Gi", wantField: "spec.parameters.autoscaleMin"},
		{name: "inverted", min: "2Gi", max: "1Gi", wantField: "spec.parameters.autoscaleMax"},
		{name: "valid", min: "512Mi", max: "2Gi"},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			raw := fmt.Sprintf(`{"autoscaleMin":%q,"autoscaleMax":%q}`, tt.min, tt.max)
			instance := &corev1alpha1.Instance{
				Spec: corev1alpha1.InstanceSpec{
					Parameters: &runtime.RawExtension{Raw: []byte(raw)},
				},
			}

			result := New().Validate(controller.ValidationInput{Instance: instance})
			if tt.wantField == "" {
				assert.Empty(t, result.Errors)
				return
			}
			require.Len(t, result.Errors, 1)
			assert.Equal(t, tt.wantField, result.Errors[0].Field)
		})
	}
}

func TestValidateRepointControls(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		instance   string
		parameters string
		wantField  string
	}{
		{
			name:       "root reset",
			instance:   "orders",
			parameters: `{"reset":"reset-1"}`,
			wantField:  "spec.parameters.reset",
		},
		{
			name:       "replica reset",
			instance:   "orders-ro",
			parameters: `{"parent":"orders","replicaOf":"orders","reset":"reset-1"}`,
			wantField:  "spec.parameters.reset",
		},
		{
			name:       "replica restore",
			instance:   "orders-ro",
			parameters: `{"replicaOf":"orders","restore":{"id":"restore-1","source":"orders-ro","at":"2026-12-18T08:00:00Z"}}`,
			wantField:  "spec.parameters.restore",
		},
		{
			name:       "self restore without point",
			instance:   "orders",
			parameters: `{"restore":{"id":"restore-1","source":"orders"}}`,
			wantField:  "spec.parameters.restore.at",
		},
		{
			name:       "preserve under same name",
			instance:   "orders",
			parameters: `{"restore":{"id":"restore-1","source":"orders","at":"2026-12-18T08:00:00Z","preserveAs":"orders"}}`,
			wantField:  "spec.parameters.restore.preserveAs",
		},
		{
			name:       "reset and restore",
			instance:   "orders-dev",
			parameters: `{"parent":"orders","reset":"reset-1","restore":{"id":"restore-1","source":"orders-dev","at":"2026-12-18T08:00:00Z"}}`,
			wantField:  "spec.parameters.restore",
		},
		{
			name:       "valid child reset",
			instance:   "orders-dev",
			parameters: `{"parent":"orders","reset":"reset-1"}`,
		},
		{
			name:       "valid self restore",
			instance:   "orders",
			parameters: `{"restore":{"id":"restore-1","source":"orders","at":"2026-12-18T08:00:00Z","preserveAs":"orders-before"}}`,
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			instance := &corev1alpha1.Instance{
				ObjectMeta: metav1.ObjectMeta{Name: tt.instance},
				Spec: corev1alpha1.InstanceSpec{
					Parameters: &runtime.RawExtension{Raw: []byte(tt.parameters)},
				},
			}

			result := New().Validate(controller.ValidationInput{Instance: instance})
			if tt.wantField == "" {
				assert.Empty(t, result.Errors)
				return
			}
			var found bool
			for _, err := range result.Errors {
				if err.Field == tt.wantField {
					found = true
				}
			}
			assert.True(t, found, "errors: %v", result.Errors)
		})
	}
}
