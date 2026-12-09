package provider

import (
	"encoding/json"
	"fmt"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/openeverest/provider-peat/definition"
	"github.com/openeverest/provider-peat/internal/common"
)

var (
	databaseGVK = schema.GroupVersionKind{
		Group:   "peat.zabaca.com",
		Version: "v1alpha1",
		Kind:    "Database",
	}

	databaseListGVK = databaseGVK.GroupVersion().WithKind("DatabaseList")
)

var _ controller.ProviderInterface = (*Provider)(nil)

// Provider implements the PEAT Database integration.
type Provider struct {
	controller.BaseProvider
}

// New creates a Provider.
func New() *Provider {
	return &Provider{
		BaseProvider: controller.BaseProvider{
			ProviderName: common.ProviderName,
			SchemeFuncs:  []func(*runtime.Scheme) error{registerDatabaseTypes},
			WatchConfigs: []controller.WatchConfig{databaseWatch()},
		},
	}
}

func registerDatabaseTypes(s *runtime.Scheme) error {
	s.AddKnownTypeWithName(databaseGVK, &unstructured.Unstructured{})
	s.AddKnownTypeWithName(databaseListGVK, &unstructured.UnstructuredList{})
	metav1.AddToGroupVersion(s, databaseGVK.GroupVersion())
	return nil
}

func databaseWatch() controller.WatchConfig {
	db := &unstructured.Unstructured{}
	db.SetGroupVersionKind(databaseGVK)
	return controller.WatchOwned(db)
}

// Sync creates or updates the PEAT Database represented by an Instance.
func (p *Provider) Sync(c *controller.Context) error {
	engine, ok := c.Spec().Components[common.ComponentEngine]
	if !ok {
		return fmt.Errorf("instance %q has no %q component", c.Name(), common.ComponentEngine)
	}

	parameters, err := readParameters(c.Spec().Parameters)
	if err != nil {
		return fmt.Errorf("read PEAT parameters: %w", err)
	}
	db, err := newDatabase(c.Name(), c.Namespace(), engine.Version, parameters)
	if err != nil {
		return fmt.Errorf("build PEAT Database: %w", err)
	}
	return c.Apply(db)
}

func newDatabase(
	name, namespace, version string,
	parameters definition.Parameters,
) (*unstructured.Unstructured, error) {
	pgVersion, err := strconv.Atoi(version)
	if err != nil {
		return nil, fmt.Errorf("invalid PostgreSQL version %q", version)
	}
	if pgVersion != 18 && pgVersion != 19 {
		return nil, fmt.Errorf("unsupported PostgreSQL version %q", version)
	}

	spec := map[string]any{
		"pgVersion": int64(pgVersion),
	}
	if parameters.Parent != "" {
		spec["parent"] = parameters.Parent
	}
	if parameters.At != "" {
		spec["at"] = parameters.At
	}

	db := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": databaseGVK.GroupVersion().String(),
			"kind":       databaseGVK.Kind,
			"metadata": map[string]any{
				"name":      name,
				"namespace": namespace,
			},
			"spec": spec,
		},
	}
	db.SetGroupVersionKind(databaseGVK)
	return db, nil
}

func readParameters(raw *runtime.RawExtension) (definition.Parameters, error) {
	var parameters definition.Parameters
	if raw == nil || len(raw.Raw) == 0 {
		return parameters, nil
	}
	if err := json.Unmarshal(raw.Raw, &parameters); err != nil {
		return parameters, err
	}
	return parameters, nil
}

// Status translates PEAT's Database phase and login objects into OpenEverest status.
func (p *Provider) Status(c *controller.Context) (controller.Status, error) {
	db := &unstructured.Unstructured{}
	db.SetGroupVersionKind(databaseGVK)
	if err := c.Get(db, c.Name()); err != nil {
		if apierrors.IsNotFound(err) {
			return controller.Progressing("waiting for PEAT Database creation"), nil
		}
		return controller.Status{}, fmt.Errorf("get PEAT Database: %w", err)
	}

	peatStatus, err := readDatabaseStatus(db)
	if err != nil {
		return controller.Status{}, err
	}
	if peatStatus.ObservedGeneration != 0 &&
		peatStatus.ObservedGeneration < db.GetGeneration() {
		return controller.Progressing("waiting for PEAT to observe the requested generation"), nil
	}

	switch peatStatus.Phase {
	case "Ready":
		return p.readyStatus(c, peatStatus)
	case "Closed":
		message := statusMessage(peatStatus.Message, "database is closed")
		return controller.Progressing(message).
			WithUnavailable("Closed", message).
			WithProblem("DatabaseClosed", message), nil
	case "Failed":
		message := statusMessage(peatStatus.Message, "PEAT reported the database as failed")
		return controller.Failed(message).
			WithTerminalProblem("PeatDatabaseFailed", message), nil
	case "Creating":
		return controller.Progressing(statusMessage(peatStatus.Message, "PEAT is creating the database")), nil
	case "Moving":
		return controller.Progressing(statusMessage(peatStatus.Message, "PEAT is moving the database")), nil
	case "Deleting":
		return controller.Progressing(statusMessage(peatStatus.Message, "PEAT is deleting the database")), nil
	case "":
		return controller.Progressing("waiting for PEAT to report database status"), nil
	default:
		return controller.Progressing(fmt.Sprintf("waiting for PEAT phase %q", peatStatus.Phase)), nil
	}
}

func (p *Provider) readyStatus(c *controller.Context, status peatDatabaseStatus) (controller.Status, error) {
	loginSecretName := status.LoginSecret
	if loginSecretName == "" {
		loginSecretName = c.Name() + "-login"
	}

	login := &corev1.Secret{}
	if err := c.Get(login, loginSecretName); err != nil {
		if apierrors.IsNotFound(err) {
			return controller.Progressing("waiting for PEAT login Secret"), nil
		}
		return controller.Status{}, fmt.Errorf("get PEAT login Secret %q: %w", loginSecretName, err)
	}

	details := connectionDetailsFromSecret(login)
	var ca *corev1.ConfigMap
	if status.CAConfigMap != "" {
		ca = &corev1.ConfigMap{}
		if err := c.Get(ca, status.CAConfigMap); err != nil {
			if apierrors.IsNotFound(err) {
				return controller.Progressing("waiting for PEAT CA ConfigMap"), nil
			}
			return controller.Status{}, fmt.Errorf("get PEAT CA ConfigMap %q: %w", status.CAConfigMap, err)
		}
		if certificate := ca.Data["ca.crt"]; certificate != "" {
			details.AdditionalProperties["ca.crt"] = certificate
		}
	}

	return controller.ReadyWithConnectionDetails(details), nil
}

func connectionDetailsFromSecret(secret *corev1.Secret) controller.ConnectionDetails {
	value := func(key string) string {
		return string(secret.Data[key])
	}
	host := value("serviceHost")
	if host == "" {
		host = value("host")
	}
	return controller.ConnectionDetails{
		Type:     "postgresql",
		Host:     host,
		Port:     value("port"),
		Username: value("username"),
		Password: value("password"),
		URI:      value("url"),
		AdditionalProperties: map[string]string{
			"database":    value("dbname"),
			"serviceHost": value("serviceHost"),
		},
	}
}

type peatDatabaseStatus struct {
	Phase              string
	Message            string
	LoginSecret        string
	CAConfigMap        string
	ObservedGeneration int64
}

func readDatabaseStatus(db *unstructured.Unstructured) (peatDatabaseStatus, error) {
	status := peatDatabaseStatus{}
	var found bool
	var err error
	if status.Phase, found, err = unstructured.NestedString(db.Object, "status", "phase"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.phase: %w", err)
	} else if !found {
		status.Phase = ""
	}
	if status.Message, _, err = unstructured.NestedString(db.Object, "status", "message"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.message: %w", err)
	}
	if status.LoginSecret, _, err = unstructured.NestedString(db.Object, "status", "loginSecret"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.loginSecret: %w", err)
	}
	if status.CAConfigMap, _, err = unstructured.NestedString(db.Object, "status", "caConfigMap"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.caConfigMap: %w", err)
	}
	if status.ObservedGeneration, _, err = unstructured.NestedInt64(
		db.Object,
		"status",
		"observedGeneration",
	); err != nil {
		return status, fmt.Errorf("read PEAT Database status.observedGeneration: %w", err)
	}
	return status, nil
}

func statusMessage(message, fallback string) string {
	if message != "" {
		return message
	}
	return fallback
}

// Cleanup relies on the owner reference set by Context.Apply.
func (p *Provider) Cleanup(c *controller.Context) error {
	log.FromContext(c.Context()).Info("Cleaning up PEAT instance", "name", c.Name())
	return nil
}
