package provider

import (
	"k8s.io/apimachinery/pkg/util/validation/field"

	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/openeverest/provider-peat/internal/common"
)

// Validate checks the rules about the Instance alone and returns every error
// with its field path. It gets no client, so it cannot read the cluster.
//
// The runtime calls it before every Sync, once the Instance matches the
// topologies, components, versions, parameter schemas and supportedFields the
// Provider declares, so it can rely on those. A rule on a single field is
// better declared: a +kubebuilder:validation marker on a parameters type, or
// a bound in supportedFields. Write the rules across fields here.
//
// A rule about another object's contents, such as the keys of a Secret, goes
// in an optional ValidateReferences(c *controller.Context) (field.ErrorList,
// error) method.
func (p *Provider) Validate(in controller.ValidationInput) controller.ValidationResult {
	var errs field.ErrorList

	parameters, err := readParameters(in.Instance.Spec.Parameters)
	if err != nil {
		errs = append(errs, field.Invalid(
			field.NewPath("spec", "parameters"),
			string(in.Instance.Spec.Parameters.Raw),
			"must be a valid PEAT parameters object",
		))
		return controller.ValidationResult{Errors: errs}
	}
	if parameters.At != "" && parameters.Parent == "" {
		errs = append(errs, field.Required(
			field.NewPath("spec", "parameters", "parent"),
			"required when at is set",
		))
	}
	if parameters.Parent != "" && parameters.Parent == in.Instance.Name {
		errs = append(errs, field.Invalid(
			field.NewPath("spec", "parameters", "parent"),
			parameters.Parent,
			"cannot branch from itself",
		))
	}

	return controller.ValidationResult{
		Errors:   errs,
		Warnings: ignoredFieldWarnings(in.Instance),
	}
}

func ignoredFieldWarnings(instance *corev1alpha1.Instance) []string {
	warnings := make([]string, 0)
	warn := func(path *field.Path) {
		warnings = append(warnings, path.String()+
			": accepted for backward compatibility but unsupported by provider-peat; the value is ignored")
	}

	if instance.Spec.Backup != nil {
		warn(field.NewPath("spec", "backup"))
	}
	if instance.Spec.DataSource != nil {
		warn(field.NewPath("spec", "dataSource"))
	}
	if instance.Spec.UserSecretRef != nil {
		warn(field.NewPath("spec", "userSecretRef"))
	}
	if instance.Spec.Monitoring != nil {
		warn(field.NewPath("spec", "monitoring"))
	}

	engine, ok := instance.Spec.Components[common.ComponentEngine]
	if !ok {
		return warnings
	}
	enginePath := field.NewPath("spec", "components").Key(common.ComponentEngine)
	if engine.Image != "" {
		warn(enginePath.Child("image"))
	}
	if engine.Storage != nil {
		warn(enginePath.Child("storage"))
	}
	if engine.Resources != nil {
		warn(enginePath.Child("resources"))
	}
	if engine.Replicas != nil {
		warn(enginePath.Child("replicas"))
	}
	if engine.SchedulingPolicy != nil {
		warn(enginePath.Child("schedulingPolicy"))
	}
	if engine.Service != nil {
		warn(enginePath.Child("service"))
	}

	return warnings
}
