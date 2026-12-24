package provider

import (
	"fmt"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation/field"

	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/openeverest/provider-peat/definition"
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
	if parameters.ReplicaOf != "" && parameters.ReplicaOf == in.Instance.Name {
		errs = append(errs, field.Invalid(
			field.NewPath("spec", "parameters", "replicaOf"),
			parameters.ReplicaOf,
			"cannot replicate itself",
		))
	}
	if parameters.ReplicaOf != "" && (parameters.Parent != "" || parameters.At != "") {
		errs = append(errs, field.Invalid(
			field.NewPath("spec", "parameters", "replicaOf"),
			parameters.ReplicaOf,
			"cannot be combined with branch or restore parameters",
		))
	}
	if in.Old != nil {
		oldParameters, oldErr := readParameters(in.Old.Spec.Parameters)
		if oldErr == nil {
			parameterPath := field.NewPath("spec", "parameters")
			if oldParameters.Parent != parameters.Parent {
				errs = append(errs, field.Invalid(
					parameterPath.Child("parent"),
					parameters.Parent,
					"cannot change after the PEAT Database is created",
				))
			}
			if oldParameters.At != parameters.At {
				errs = append(errs, field.Invalid(
					parameterPath.Child("at"),
					parameters.At,
					"cannot change after the PEAT Database is created",
				))
			}
			if oldParameters.ReplicaOf != parameters.ReplicaOf {
				errs = append(errs, field.Invalid(
					parameterPath.Child("replicaOf"),
					parameters.ReplicaOf,
					"cannot change after the PEAT Database is created",
				))
			}
		}
		oldVersion, oldOK := instancePostgresVersion(in.Old)
		newVersion, newOK := instancePostgresVersion(in.Instance)
		versionPath := field.NewPath("spec", "components").Key(common.ComponentEngine).Child("version")
		switch {
		case oldOK && newOK && newVersion < oldVersion:
			errs = append(errs, field.Invalid(
				versionPath,
				strconv.Itoa(newVersion),
				"PostgreSQL versions cannot be lowered; use a PEAT moveBack request only while the old copy is retained",
			))
		case oldOK && newOK && newVersion > oldVersion && parameters.ReplicaOf != "":
			errs = append(errs, field.Invalid(
				versionPath,
				strconv.Itoa(newVersion),
				"PEAT replicas inherit their primary version and cannot be moved independently",
			))
		}
	}

	if parameters.MoveBack != "" && parameters.ReplicaOf != "" {
		errs = append(errs, field.Invalid(
			field.NewPath("spec", "parameters", "moveBack"),
			parameters.MoveBack,
			"PEAT replicas cannot move back independently of their primary",
		))
	}
	if parameters.Pooled && parameters.ReplicaOf != "" {
		errs = append(errs, field.Invalid(
			field.NewPath("spec", "parameters", "pooled"),
			parameters.Pooled,
			"PEAT pooled addresses are not available for read replicas",
		))
	}
	errs = append(errs, validateAutoscale(
		field.NewPath("spec", "parameters"),
		parameters.AutoscaleMin,
		parameters.AutoscaleMax,
	)...)
	errs = append(errs, validateRepoint(
		field.NewPath("spec", "parameters"),
		in.Instance,
		parameters,
	)...)
	if parameters.RehearseMove != "" {
		target, err := rehearsalTarget(parameters.RehearseMove)
		current, hasCurrent := instancePostgresVersion(in.Instance)
		switch {
		case err != nil:
			errs = append(errs, field.Invalid(
				field.NewPath("spec", "parameters", "rehearseMove"),
				parameters.RehearseMove,
				err.Error(),
			))
		case target != 18 && target != 19:
			errs = append(errs, field.Invalid(
				field.NewPath("spec", "parameters", "rehearseMove"),
				parameters.RehearseMove,
				"target version must be one of 18 or 19",
			))
		case hasCurrent && target <= current:
			errs = append(errs, field.Invalid(
				field.NewPath("spec", "parameters", "rehearseMove"),
				parameters.RehearseMove,
				"target version must be newer than the requested PostgreSQL version",
			))
		}
	}

	engine, ok := in.Instance.Spec.Components[common.ComponentEngine]
	if ok {
		errs = append(errs, validateEngineMemory(
			field.NewPath("spec", "components").Key(common.ComponentEngine),
			engine,
		)...)
	}

	return controller.ValidationResult{
		Errors:   errs,
		Warnings: ignoredFieldWarnings(in.Instance),
	}
}

func validateRepoint(path *field.Path, instance *corev1alpha1.Instance, parameters definition.Parameters) field.ErrorList {
	var errs field.ErrorList
	if parameters.Reset != "" && parameters.Restore != nil {
		errs = append(errs, field.Invalid(
			path.Child("restore"),
			parameters.Restore,
			"cannot be combined with reset in one request",
		))
	}
	if parameters.Reset != "" {
		if parameters.Parent == "" {
			errs = append(errs, field.Invalid(
				path.Child("reset"),
				parameters.Reset,
				"PEAT can reset only a branch that has a parent",
			))
		}
		if parameters.ReplicaOf != "" {
			errs = append(errs, field.Invalid(
				path.Child("reset"),
				parameters.Reset,
				"PEAT replicas cannot be reset in place",
			))
		}
	}
	if parameters.Restore == nil {
		return errs
	}
	restorePath := path.Child("restore")
	if parameters.ReplicaOf != "" {
		errs = append(errs, field.Invalid(
			restorePath,
			parameters.Restore,
			"PEAT replicas cannot be restored in place",
		))
	}
	if parameters.Restore.Source == instance.Name && parameters.Restore.At == "" {
		errs = append(errs, field.Required(
			restorePath.Child("at"),
			"required when restoring this database from its own history",
		))
	}
	if parameters.Restore.PreserveAs == instance.Name {
		errs = append(errs, field.Invalid(
			restorePath.Child("preserveAs"),
			parameters.Restore.PreserveAs,
			"cannot preserve the replaced state under the database's own name",
		))
	}
	return errs
}

func instancePostgresVersion(instance *corev1alpha1.Instance) (int, bool) {
	if instance == nil {
		return 0, false
	}
	component, ok := instance.Spec.Components[common.ComponentEngine]
	if !ok {
		return 0, false
	}
	value := component.Version
	if value == "" {
		value = instance.Spec.Version
	}
	version, err := strconv.Atoi(value)
	return version, err == nil
}

func rehearsalTarget(request string) (int, error) {
	versionText, _, _ := strings.Cut(request, "@")
	version, err := strconv.Atoi(versionText)
	if err != nil {
		return 0, fmt.Errorf("must start with a PostgreSQL version and optional @token")
	}
	return version, nil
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
		warnings = append(warnings, field.NewPath("spec", "dataSource").String()+
			": unsupported by provider-peat; a new Instance that sets it gets no database. "+
			"Use spec.parameters.parent and spec.parameters.at to branch from an existing database")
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
	if hasUnsupportedResourceFields(engine.Resources) {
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

func validateEngineMemory(path *field.Path, engine corev1alpha1.ComponentSpec) field.ErrorList {
	if engine.Resources == nil {
		return nil
	}
	var errs field.ErrorList
	request, hasRequest := engine.Resources.Requests[corev1.ResourceMemory]
	limit, hasLimit := engine.Resources.Limits[corev1.ResourceMemory]
	if hasRequest && request.Sign() <= 0 {
		errs = append(errs, field.Invalid(
			path.Child("resources", "requests", "memory"),
			request.String(),
			"must be greater than zero",
		))
	}
	if hasLimit && limit.Sign() <= 0 {
		errs = append(errs, field.Invalid(
			path.Child("resources", "limits", "memory"),
			limit.String(),
			"must be greater than zero",
		))
	}
	if hasRequest && hasLimit && limit.Cmp(request) < 0 {
		errs = append(errs, field.Invalid(
			path.Child("resources", "limits", "memory"),
			limit.String(),
			"must be greater than or equal to the memory request",
		))
	}
	return errs
}

func validateAutoscale(path *field.Path, minText, maxText string) field.ErrorList {
	if minText == "" && maxText == "" {
		return nil
	}
	if minText == "" {
		return field.ErrorList{field.Required(
			path.Child("autoscaleMin"),
			"required when autoscaleMax is set",
		)}
	}
	if maxText == "" {
		return field.ErrorList{field.Required(
			path.Child("autoscaleMax"),
			"required when autoscaleMin is set",
		)}
	}

	var errs field.ErrorList
	min, err := resource.ParseQuantity(minText)
	if err != nil || min.Sign() <= 0 {
		errs = append(errs, field.Invalid(
			path.Child("autoscaleMin"),
			minText,
			"must be a positive Kubernetes quantity",
		))
	}
	max, err := resource.ParseQuantity(maxText)
	if err != nil || max.Sign() <= 0 {
		errs = append(errs, field.Invalid(
			path.Child("autoscaleMax"),
			maxText,
			"must be a positive Kubernetes quantity",
		))
	}
	if len(errs) == 0 && max.Cmp(min) < 0 {
		errs = append(errs, field.Invalid(
			path.Child("autoscaleMax"),
			maxText,
			"must be greater than or equal to autoscaleMin",
		))
	}
	return errs
}

func hasUnsupportedResourceFields(resources *corev1.ResourceRequirements) bool {
	if resources == nil {
		return false
	}
	for name := range resources.Requests {
		if name != corev1.ResourceMemory {
			return true
		}
	}
	for name := range resources.Limits {
		if name != corev1.ResourceMemory {
			return true
		}
	}
	return len(resources.Claims) != 0
}
