package provider

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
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
			WatchConfigs: []controller.WatchConfig{
				databaseWatch(),
				connectionSecretWatch(),
				connectionCAWatch(),
			},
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

func connectionSecretWatch() controller.WatchConfig {
	return controller.WatchExternal(
		&corev1.Secret{},
		handler.EnqueueRequestsFromMapFunc(connectionObjectRequests),
		controller.ResourceVersionChangedPredicate,
	)
}

func connectionCAWatch() controller.WatchConfig {
	return controller.WatchExternal(
		&corev1.ConfigMap{},
		handler.EnqueueRequestsFromMapFunc(connectionObjectRequests),
		controller.ResourceVersionChangedPredicate,
	)
}

func connectionObjectRequests(_ context.Context, obj client.Object) []reconcile.Request {
	seen := make(map[types.NamespacedName]struct{})
	requests := make([]reconcile.Request, 0, len(obj.GetOwnerReferences()))
	for _, owner := range obj.GetOwnerReferences() {
		if owner.APIVersion != databaseGVK.GroupVersion().String() ||
			owner.Kind != databaseGVK.Kind ||
			owner.Name == "" {
			continue
		}
		name := types.NamespacedName{Namespace: obj.GetNamespace(), Name: owner.Name}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		requests = append(requests, reconcile.Request{NamespacedName: name})
	}
	return requests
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
	db, err := newDatabase(c.Name(), c.Namespace(), engine, parameters)
	if err != nil {
		return fmt.Errorf("build PEAT Database: %w", err)
	}
	if err := refuseUnsupportedDataSource(c); err != nil {
		return err
	}
	return c.Apply(db)
}

// refuseUnsupportedDataSource stops a new Instance that asks to be seeded from
// a data source: creating its Database would hand the user an empty database
// that looks restored. An Instance whose Database already exists is left alone.
func refuseUnsupportedDataSource(c *controller.Context) error {
	if c.Spec().DataSource == nil {
		return nil
	}
	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(databaseGVK)
	exists, err := c.Exists(existing, c.Name())
	if err != nil {
		return fmt.Errorf("check PEAT Database %q: %w", c.Name(), err)
	}
	if exists {
		return nil
	}
	return &controller.DataSourceConfigError{
		Reason: "DataSourceUnsupported",
		Message: "provider-peat cannot create a database from spec.dataSource; " +
			"use spec.parameters.parent and spec.parameters.at to branch from an existing database",
	}
}

func newDatabase(
	name, namespace string,
	engine corev1alpha1.ComponentSpec,
	parameters definition.Parameters,
) (*unstructured.Unstructured, error) {
	pgVersion, err := strconv.Atoi(engine.Version)
	if err != nil {
		return nil, fmt.Errorf("invalid PostgreSQL version %q", engine.Version)
	}
	if pgVersion != 18 && pgVersion != 19 {
		return nil, fmt.Errorf("unsupported PostgreSQL version %q", engine.Version)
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
	if parameters.ReplicaOf != "" {
		spec["replicaOf"] = parameters.ReplicaOf
	}
	if parameters.IdleAfter != "" {
		spec["idleAfter"] = parameters.IdleAfter
	}
	if parameters.Closed {
		spec["closed"] = true
	}
	spec["pooled"] = parameters.Pooled
	if parameters.Stop != "" {
		spec["requests"] = map[string]any{"stop": parameters.Stop}
	}
	if parameters.KeepOldFor != "" {
		spec["keepOldFor"] = parameters.KeepOldFor
	}
	if parameters.MoveVerify != "" {
		spec["moveVerify"] = parameters.MoveVerify
	}
	requests, _ := spec["requests"].(map[string]any)
	if requests == nil {
		requests = map[string]any{}
	}
	if parameters.RehearseMove != "" {
		requests["rehearseMove"] = parameters.RehearseMove
	}
	if parameters.RetryMove != "" {
		requests["retryMove"] = parameters.RetryMove
	}
	if parameters.MoveBack != "" {
		requests["moveBack"] = parameters.MoveBack
	}
	if parameters.Rollover != "" {
		requests["rollover"] = parameters.Rollover
	}
	if parameters.Reset != "" {
		requests["reset"] = parameters.Reset
	}
	if parameters.Restore != nil {
		restore := map[string]any{
			"id":     parameters.Restore.ID,
			"source": parameters.Restore.Source,
		}
		if parameters.Restore.At != "" {
			restore["at"] = parameters.Restore.At
		}
		if parameters.Restore.PreserveAs != "" {
			restore["preserveAs"] = parameters.Restore.PreserveAs
		}
		requests["restore"] = restore
	}
	if len(requests) != 0 {
		spec["requests"] = requests
	}
	if parameters.RolloverAutomatic != nil {
		spec["rollover"] = map[string]any{"automatic": *parameters.RolloverAutomatic}
	}
	if parameters.AutoscaleMin != "" || parameters.AutoscaleMax != "" {
		spec["autoscale"] = map[string]any{
			"min": parameters.AutoscaleMin,
			"max": parameters.AutoscaleMax,
		}
	}
	if engine.Resources != nil {
		memory := make(map[string]any, 2)
		if request, ok := engine.Resources.Requests[corev1.ResourceMemory]; ok {
			memory["request"] = request.String()
		}
		if limit, ok := engine.Resources.Limits[corev1.ResourceMemory]; ok {
			memory["limit"] = limit.String()
		}
		if len(memory) != 0 {
			spec["memory"] = memory
		}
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
			WithProblem("DatabaseClosed", message).
			WithDesiredReplicas(common.ComponentEngine, 0), nil
	case "Failed":
		message := statusMessage(peatStatus.Message, "PEAT reported the database as failed")
		return controller.Failed(message).
			WithTerminalProblem("PeatDatabaseFailed", message), nil
	case "Creating":
		return controller.Progressing(statusMessage(peatStatus.Message, "PEAT is creating the database")).
			WithDesiredReplicas(common.ComponentEngine, 1), nil
	case "Moving":
		message := statusMessage(peatStatus.Move.Message,
			statusMessage(peatStatus.Message, "PEAT is moving the database"))
		return controller.Progressing(message).
			WithOperation(
				corev1alpha1.ConditionUpgrading,
				"PeatMove",
				message,
			).
			WithDesiredReplicas(common.ComponentEngine, 1), nil
	case "Resetting", "Restoring":
		message := statusMessage(
			peatStatus.Repoint.Message,
			statusMessage(peatStatus.Message, "PEAT is replacing the database timeline"),
		)
		return controller.Progressing(message).
			WithOperation(corev1alpha1.ConditionUpgrading, "PeatRepoint", message).
			WithDesiredReplicas(common.ComponentEngine, 1), nil
	case "Deleting":
		return controller.Progressing(statusMessage(peatStatus.Message, "PEAT is deleting the database")).
			WithDesiredReplicas(common.ComponentEngine, 0), nil
	case "":
		return controller.Progressing("waiting for PEAT to report database status"), nil
	default:
		return controller.Progressing(fmt.Sprintf("waiting for PEAT phase %q", peatStatus.Phase)), nil
	}
}

func (p *Provider) readyStatus(c *controller.Context, status peatDatabaseStatus) (controller.Status, error) {
	parameters, err := readParameters(c.Spec().Parameters)
	if err != nil {
		return controller.Status{}, fmt.Errorf("read PEAT parameters: %w", err)
	}
	if pending, ok := stopProgressStatus(parameters.Stop, status); ok {
		return pending, nil
	}
	if pending, ok := rolloverProgressStatus(parameters.Rollover, status); ok {
		return pending, nil
	}
	if pending, ok := repointProgressStatus(parameters, status); ok {
		return pending, nil
	}

	loginSecretName := status.LoginSecret
	if loginSecretName == "" {
		loginSecretName = c.Name() + "-login"
	}

	login := &corev1.Secret{}
	if err := c.Get(login, loginSecretName); err != nil {
		if apierrors.IsNotFound(err) {
			return tlsStatus("waiting for PEAT login Secret"), nil
		}
		return controller.Status{}, fmt.Errorf("get PEAT login Secret %q: %w", loginSecretName, err)
	}

	details, err := connectionDetailsFromSecret(login, parameters.Pooled)
	if err != nil {
		message := fmt.Sprintf("PEAT login Secret %q cannot provide secure connection details: %v", loginSecretName, err)
		return tlsStatus(message), nil
	}
	details.AdditionalProperties["pooled"] = strconv.FormatBool(parameters.Pooled)
	if status.CAConfigMap == "" {
		return tlsStatus("PEAT did not publish its CA ConfigMap"), nil
	}
	ca := &corev1.ConfigMap{}
	if err := c.Get(ca, status.CAConfigMap); err != nil {
		if apierrors.IsNotFound(err) {
			return tlsStatus("waiting for PEAT CA ConfigMap"), nil
		}
		return controller.Status{}, fmt.Errorf("get PEAT CA ConfigMap %q: %w", status.CAConfigMap, err)
	}
	certificate := ca.Data["ca.crt"]
	if err := validateCAPEM([]byte(certificate), time.Now()); err != nil {
		return tlsStatus(fmt.Sprintf("PEAT CA ConfigMap %q is unusable: %v", status.CAConfigMap, err)), nil
	}
	details.AdditionalProperties["ca.crt"] = certificate
	if parameters.Stop != "" {
		details.AdditionalProperties["stop.requested"] = parameters.Stop
	}
	if status.AnsweredStop != "" {
		details.AdditionalProperties["stop.answered"] = status.AnsweredStop
	}
	if parameters.Rollover != "" {
		details.AdditionalProperties["rollover.requested"] = parameters.Rollover
	}
	if status.AnsweredRollover != "" {
		details.AdditionalProperties["rollover.answered"] = status.AnsweredRollover
	}
	if parameters.Reset != "" {
		details.AdditionalProperties["reset.requested"] = parameters.Reset
	}
	if status.AnsweredReset != "" {
		details.AdditionalProperties["reset.answered"] = status.AnsweredReset
	}
	if parameters.Restore != nil {
		details.AdditionalProperties["restore.requested"] = parameters.Restore.ID
		details.AdditionalProperties["restore.source"] = parameters.Restore.Source
		if parameters.Restore.At != "" {
			details.AdditionalProperties["restore.at"] = parameters.Restore.At
		}
		if parameters.Restore.PreserveAs != "" {
			details.AdditionalProperties["restore.preserveAs"] = parameters.Restore.PreserveAs
		}
	}
	if status.AnsweredRestore != "" {
		details.AdditionalProperties["restore.answered"] = status.AnsweredRestore
	}
	if parameters.ReplicaOf != "" {
		details.AdditionalProperties["replicaOf"] = parameters.ReplicaOf
	}
	if parameters.AutoscaleMin != "" {
		details.AdditionalProperties["autoscale.min"] = parameters.AutoscaleMin
		details.AdditionalProperties["autoscale.max"] = parameters.AutoscaleMax
	}

	out := readyWithPeatStatus(details, status)
	if parameters.Pooled && details.AdditionalProperties["pooledUrl"] == "" {
		message := "PEAT did not publish pooled connection details; check the Platform's pooler configuration"
		out = out.WithProblem("PeatPooledConnectionUnavailable", message)
	}
	return out, nil
}

func readyWithPeatStatus(details controller.ConnectionDetails, status peatDatabaseStatus) controller.Status {
	desired := desiredReplicas(status.Awake)
	if status.PGVersion != 0 {
		details.AdditionalProperties["pgVersion"] = strconv.FormatInt(status.PGVersion, 10)
	}
	if status.Awake != nil {
		details.AdditionalProperties["awake"] = strconv.FormatBool(*status.Awake)
	}
	if status.Memory.Request != "" {
		details.AdditionalProperties["memory.request"] = status.Memory.Request
	}
	if status.Memory.Limit != "" {
		details.AdditionalProperties["memory.limit"] = status.Memory.Limit
	}
	if status.Resize != "" {
		details.AdditionalProperties["resize"] = status.Resize
	}
	if status.Scaled != "" {
		details.AdditionalProperties["scaled"] = status.Scaled
	}
	addStepStatusFacts(details.AdditionalProperties, status.Step)
	addRepointStatusFacts(details.AdditionalProperties, status.Repoint)
	if status.Move.From != 0 {
		details.AdditionalProperties["move.from"] = strconv.FormatInt(status.Move.From, 10)
	}
	if status.Move.To != 0 {
		details.AdditionalProperties["move.to"] = strconv.FormatInt(status.Move.To, 10)
	}
	if status.Move.State != "" {
		details.AdditionalProperties["move.state"] = status.Move.State
	}
	if status.Move.Verify != "" {
		details.AdditionalProperties["move.verify"] = status.Move.Verify
	}
	if status.Move.Rehearsal != nil {
		details.AdditionalProperties["move.rehearsal"] = strconv.FormatBool(*status.Move.Rehearsal)
	}
	if status.Mode != "" {
		details.AdditionalProperties["mode"] = status.Mode
		details.AdditionalProperties["readOnly"] = strconv.FormatBool(status.Mode == "replica")
	}
	if status.Mode == "replica" && status.RecordParent != "" {
		details.AdditionalProperties["replicaOf"] = status.RecordParent
	}
	if status.Rollover.ID != "" {
		details.AdditionalProperties["rollover.id"] = status.Rollover.ID
	}
	if status.Rollover.Kind != "" {
		details.AdditionalProperties["rollover.kind"] = status.Rollover.Kind
	}
	if status.Rollover.State != "" {
		details.AdditionalProperties["rollover.state"] = status.Rollover.State
	}
	if status.Rollover.Why != "" {
		details.AdditionalProperties["rollover.why"] = status.Rollover.Why
	}
	if status.Rollover.GapMs != 0 {
		details.AdditionalProperties["rollover.gapMs"] = strconv.FormatInt(status.Rollover.GapMs, 10)
	}
	if status.Rollover.SessionsCut != 0 {
		details.AdditionalProperties["rollover.sessionsCut"] = strconv.FormatInt(status.Rollover.SessionsCut, 10)
	}

	message := status.Message
	if status.Awake != nil && !*status.Awake {
		message = "PEAT database is asleep; the next client connection will wake it"
	}
	// PEAT resizes memory in place and says here why it has not yet. That is
	// neither a volume expansion nor an upgrade, so no operation reports it.
	if status.Resize != "" {
		message = strings.TrimPrefix(message+"; compute memory change pending: "+status.Resize, "; ")
	}
	out := controller.ReadyWithConnectionDetails(details).
		WithAvailable(controller.Available).
		WithDesiredReplicas(common.ComponentEngine, desired)
	out.Message = message
	if moveInProgress(status.Move.State) {
		message := statusMessage(status.Move.Message, "PEAT is moving the database")
		out = out.WithOperation(
			corev1alpha1.ConditionUpgrading,
			"PeatMove",
			message,
		)
	}
	if status.Move.State == "failed" || status.Move.State == "refused" {
		message := statusMessage(status.Move.Message, "PEAT PostgreSQL move failed")
		out = out.WithProblem("PeatMoveFailed", message)
	}
	if status.Move.BackRefused != "" {
		out = out.WithProblem("PeatMoveBackRefused", status.Move.BackRefused)
	}
	if rolloverInProgress(status.Rollover.State) {
		out = out.WithOperation(
			corev1alpha1.ConditionUpgrading,
			"PeatRollover",
			statusMessage(status.Rollover.Message, "PEAT is replacing the database compute"),
		)
	}
	if status.Rollover.State == "failed" || status.Rollover.State == "stopped" {
		out = out.WithProblem(
			"PeatRolloverFailed",
			statusMessage(status.Rollover.Message, "PEAT compute rollover failed"),
		)
	}
	if repointInProgress(status.Repoint.State) {
		out = out.WithOperation(
			corev1alpha1.ConditionUpgrading,
			"PeatRepoint",
			statusMessage(status.Repoint.Message, "PEAT is replacing the database timeline"),
		)
	}
	if status.Repoint.State == "refused" || status.Repoint.State == "recoverable-failure" {
		out = out.WithProblem(
			"PeatRepointFailed",
			statusMessage(status.Repoint.Message, "PEAT in-place reset or restore failed"),
		)
	}
	return out
}

func moveInProgress(state string) bool {
	switch state {
	case "", "done", "failed", "refused", "back":
		return false
	default:
		return true
	}
}

func rolloverInProgress(state string) bool {
	switch state {
	case "waiting", "preparing", "switching":
		return true
	default:
		return false
	}
}

func repointInProgress(state string) bool {
	return state == "preparing" || state == "switching"
}

func desiredReplicas(awake *bool) int32 {
	if awake != nil && !*awake {
		return 0
	}
	return 1
}

func stopProgressStatus(requested string, status peatDatabaseStatus) (controller.Status, bool) {
	if requested != "" && status.AnsweredStop != requested {
		return controller.Progressing(
			fmt.Sprintf("waiting for PEAT stop request %q to be acknowledged", requested),
		).WithDesiredReplicas(common.ComponentEngine, desiredReplicas(status.Awake)), true
	}
	if status.Stopping != "" {
		return controller.Progressing("PEAT is stopping the database compute").
			WithDesiredReplicas(common.ComponentEngine, desiredReplicas(status.Awake)), true
	}
	return controller.Status{}, false
}

func rolloverProgressStatus(requested string, status peatDatabaseStatus) (controller.Status, bool) {
	if requested != "" && status.AnsweredRollover != requested {
		return controller.Progressing(
			fmt.Sprintf("waiting for PEAT rollover request %q to be acknowledged", requested),
		).WithDesiredReplicas(common.ComponentEngine, desiredReplicas(status.Awake)), true
	}
	return controller.Status{}, false
}

func repointProgressStatus(parameters definition.Parameters, status peatDatabaseStatus) (controller.Status, bool) {
	switch {
	case parameters.Reset != "" && status.AnsweredReset != parameters.Reset:
		return controller.Progressing(
			fmt.Sprintf("waiting for PEAT reset request %q to be acknowledged", parameters.Reset),
		).WithDesiredReplicas(common.ComponentEngine, desiredReplicas(status.Awake)), true
	case parameters.Restore != nil && status.AnsweredRestore != parameters.Restore.ID:
		return controller.Progressing(
			fmt.Sprintf("waiting for PEAT restore request %q to be acknowledged", parameters.Restore.ID),
		).WithDesiredReplicas(common.ComponentEngine, desiredReplicas(status.Awake)), true
	default:
		return controller.Status{}, false
	}
}

func connectionDetailsFromSecret(
	secret *corev1.Secret,
	pooled bool,
) (controller.ConnectionDetails, error) {
	value := func(key string) string {
		return string(secret.Data[key])
	}
	for _, key := range []string{"host", "port", "username", "password", "dbname", "url"} {
		if value(key) == "" {
			return controller.ConnectionDetails{}, fmt.Errorf("missing %s", key)
		}
	}
	uri, err := verifyFullURI(value("url"))
	if err != nil {
		return controller.ConnectionDetails{}, err
	}
	host := value("serviceHost")
	if host == "" {
		host = value("host")
	}
	details := controller.ConnectionDetails{
		Type:     "postgresql",
		Host:     host,
		Port:     value("port"),
		Username: value("username"),
		Password: value("password"),
		URI:      uri,
		AdditionalProperties: map[string]string{
			"database":             value("dbname"),
			"serviceHost":          value("serviceHost"),
			"capabilities.repoint": "true",
		},
	}
	// Direct connections work without the pooler, so missing pooled values are
	// left out here and readyStatus reports them as a problem.
	if pooled && value("pooledHost") != "" && value("pooledServiceHost") != "" && value("pooledUrl") != "" {
		pooledURI, err := verifyFullURI(value("pooledUrl"))
		if err != nil {
			return controller.ConnectionDetails{}, fmt.Errorf("pooled URL: %w", err)
		}
		details.AdditionalProperties["pooledHost"] = value("pooledHost")
		details.AdditionalProperties["pooledServiceHost"] = value("pooledServiceHost")
		details.AdditionalProperties["pooledUrl"] = pooledURI
	}
	return details, nil
}

func verifyFullURI(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid URL")
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return "", fmt.Errorf("URL must use postgres or postgresql scheme")
	}
	if u.Hostname() == "" {
		return "", fmt.Errorf("URL has no host")
	}
	query := u.Query()
	query.Set("sslmode", "verify-full")
	u.RawQuery = query.Encode()
	return u.String(), nil
}

func validateCAPEM(contents []byte, now time.Time) error {
	remaining := contents
	found := false
	valid := false
	for len(remaining) != 0 {
		block, rest := pem.Decode(remaining)
		if block == nil {
			break
		}
		remaining = rest
		if block.Type != "CERTIFICATE" {
			return fmt.Errorf("ca.crt contains a non-certificate PEM block")
		}
		found = true
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return fmt.Errorf("ca.crt contains an invalid certificate")
		}
		if certificate.IsCA &&
			!certificate.NotBefore.After(now) &&
			!certificate.NotAfter.Before(now) {
			valid = true
		}
	}
	if !found {
		return fmt.Errorf("ca.crt contains no certificate")
	}
	if !valid {
		return fmt.Errorf("ca.crt has no CA certificate valid now")
	}
	return nil
}

func tlsStatus(message string) controller.Status {
	return controller.Progressing(message).
		WithUnavailable("ConnectionDetailsUnavailable", message).
		WithProblem("PeatTLSInvalid", message)
}

type peatDatabaseStatus struct {
	Phase              string
	Message            string
	LoginSecret        string
	CAConfigMap        string
	ObservedGeneration int64
	Awake              *bool
	PGVersion          int64
	Memory             peatMemoryStatus
	Resize             string
	Scaled             string
	Step               peatStepStatus
	Move               peatMoveStatus
	AnsweredStop       string
	AnsweredRollover   string
	AnsweredReset      string
	AnsweredRestore    string
	Rollover           peatRolloverStatus
	Repoint            peatRepointStatus
	Stopping           string
	Mode               string
	RecordParent       string
}

type peatMemoryStatus struct {
	Request string
	Limit   string
}

type peatStepStatus struct {
	Bottom         string
	Top            string
	SharedBuffers  string
	MaxConnections int64
	Cache          string
	Request        string
	Because        string
	At             string
	Held           string
	Cap            int64
	HeldAt         string
	Next           string
}

type peatMoveStatus struct {
	State       string
	Message     string
	From        int64
	To          int64
	Verify      string
	Rehearsal   *bool
	BackRefused string
}

type peatRolloverStatus struct {
	ID          string
	Kind        string
	Why         string
	State       string
	Message     string
	GapMs       int64
	SessionsCut int64
}

type peatRepointStatus struct {
	Kind         string
	Request      string
	State        string
	Source       string
	At           string
	FromTimeline string
	ToTimeline   string
	LSN          string
	PreservedAs  string
	Message      string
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
	if status.Awake, _, err = nestedBoolPointer(db.Object, "status", "awake"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.awake: %w", err)
	}
	if status.PGVersion, _, err = unstructured.NestedInt64(db.Object, "status", "pgVersion"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.pgVersion: %w", err)
	}
	if status.Memory.Request, _, err = unstructured.NestedString(
		db.Object,
		"status",
		"memory",
		"request",
	); err != nil {
		return status, fmt.Errorf("read PEAT Database status.memory.request: %w", err)
	}
	if status.Memory.Limit, _, err = unstructured.NestedString(
		db.Object,
		"status",
		"memory",
		"limit",
	); err != nil {
		return status, fmt.Errorf("read PEAT Database status.memory.limit: %w", err)
	}
	if status.Resize, _, err = unstructured.NestedString(db.Object, "status", "resize"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.resize: %w", err)
	}
	if status.Scaled, _, err = unstructured.NestedString(db.Object, "status", "scaled"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.scaled: %w", err)
	}
	for _, field := range []struct {
		target *string
		name   string
	}{
		{target: &status.Step.Bottom, name: "bottom"},
		{target: &status.Step.Top, name: "top"},
		{target: &status.Step.SharedBuffers, name: "sharedBuffers"},
		{target: &status.Step.Cache, name: "cache"},
		{target: &status.Step.Request, name: "request"},
		{target: &status.Step.Because, name: "because"},
		{target: &status.Step.At, name: "at"},
		{target: &status.Step.Held, name: "held"},
		{target: &status.Step.HeldAt, name: "heldAt"},
		{target: &status.Step.Next, name: "next"},
	} {
		if *field.target, _, err = unstructured.NestedString(
			db.Object,
			"status",
			"step",
			field.name,
		); err != nil {
			return status, fmt.Errorf("read PEAT Database status.step.%s: %w", field.name, err)
		}
	}
	if status.Step.MaxConnections, _, err = unstructured.NestedInt64(
		db.Object, "status", "step", "maxConnections",
	); err != nil {
		return status, fmt.Errorf("read PEAT Database status.step.maxConnections: %w", err)
	}
	if status.Step.Cap, _, err = unstructured.NestedInt64(
		db.Object, "status", "step", "cap",
	); err != nil {
		return status, fmt.Errorf("read PEAT Database status.step.cap: %w", err)
	}
	if status.Move.State, _, err = unstructured.NestedString(db.Object, "status", "move", "state"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.move.state: %w", err)
	}
	if status.Move.Message, _, err = unstructured.NestedString(db.Object, "status", "move", "message"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.move.message: %w", err)
	}
	if status.Move.From, _, err = unstructured.NestedInt64(db.Object, "status", "move", "from"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.move.from: %w", err)
	}
	if status.Move.To, _, err = unstructured.NestedInt64(db.Object, "status", "move", "to"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.move.to: %w", err)
	}
	if status.Move.Verify, _, err = unstructured.NestedString(db.Object, "status", "move", "verify"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.move.verify: %w", err)
	}
	if status.Move.Rehearsal, _, err = nestedBoolPointer(db.Object, "status", "move", "rehearsal"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.move.rehearsal: %w", err)
	}
	if status.Move.BackRefused, _, err = unstructured.NestedString(db.Object, "status", "move", "backRefused"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.move.backRefused: %w", err)
	}
	if status.AnsweredStop, _, err = unstructured.NestedString(
		db.Object,
		"status",
		"answered",
		"stop",
	); err != nil {
		return status, fmt.Errorf("read PEAT Database status.answered.stop: %w", err)
	}
	if status.AnsweredRollover, _, err = unstructured.NestedString(
		db.Object,
		"status",
		"answered",
		"rollover",
	); err != nil {
		return status, fmt.Errorf("read PEAT Database status.answered.rollover: %w", err)
	}
	if status.AnsweredReset, _, err = unstructured.NestedString(
		db.Object,
		"status",
		"answered",
		"reset",
	); err != nil {
		return status, fmt.Errorf("read PEAT Database status.answered.reset: %w", err)
	}
	if status.AnsweredRestore, _, err = unstructured.NestedString(
		db.Object,
		"status",
		"answered",
		"restore",
	); err != nil {
		return status, fmt.Errorf("read PEAT Database status.answered.restore: %w", err)
	}
	for _, field := range []struct {
		target *string
		name   string
	}{
		{target: &status.Rollover.ID, name: "id"},
		{target: &status.Rollover.Kind, name: "kind"},
		{target: &status.Rollover.Why, name: "why"},
		{target: &status.Rollover.State, name: "phase"},
		{target: &status.Rollover.Message, name: "message"},
	} {
		if *field.target, _, err = unstructured.NestedString(
			db.Object,
			"status",
			"rollover",
			field.name,
		); err != nil {
			return status, fmt.Errorf("read PEAT Database status.rollover.%s: %w", field.name, err)
		}
	}
	for _, field := range []struct {
		target *string
		name   string
	}{
		{target: &status.Repoint.Kind, name: "kind"},
		{target: &status.Repoint.Request, name: "request"},
		{target: &status.Repoint.State, name: "state"},
		{target: &status.Repoint.Source, name: "source"},
		{target: &status.Repoint.At, name: "at"},
		{target: &status.Repoint.FromTimeline, name: "fromTimeline"},
		{target: &status.Repoint.ToTimeline, name: "toTimeline"},
		{target: &status.Repoint.LSN, name: "lsn"},
		{target: &status.Repoint.PreservedAs, name: "preservedAs"},
		{target: &status.Repoint.Message, name: "message"},
	} {
		if *field.target, _, err = unstructured.NestedString(
			db.Object,
			"status",
			"repoint",
			field.name,
		); err != nil {
			return status, fmt.Errorf("read PEAT Database status.repoint.%s: %w", field.name, err)
		}
	}
	if status.Rollover.GapMs, _, err = unstructured.NestedInt64(
		db.Object,
		"status",
		"rollover",
		"gapMs",
	); err != nil {
		return status, fmt.Errorf("read PEAT Database status.rollover.gapMs: %w", err)
	}
	if status.Rollover.SessionsCut, _, err = unstructured.NestedInt64(
		db.Object,
		"status",
		"rollover",
		"sessionsCut",
	); err != nil {
		return status, fmt.Errorf("read PEAT Database status.rollover.sessionsCut: %w", err)
	}
	if status.Stopping, _, err = unstructured.NestedString(db.Object, "status", "stopping"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.stopping: %w", err)
	}
	if status.Mode, _, err = unstructured.NestedString(db.Object, "status", "record", "mode"); err != nil {
		return status, fmt.Errorf("read PEAT Database status.record.mode: %w", err)
	}
	if status.RecordParent, _, err = unstructured.NestedString(
		db.Object,
		"status",
		"record",
		"parent",
	); err != nil {
		return status, fmt.Errorf("read PEAT Database status.record.parent: %w", err)
	}
	return status, nil
}

func nestedBoolPointer(obj map[string]any, fields ...string) (*bool, bool, error) {
	value, found, err := unstructured.NestedBool(obj, fields...)
	if err != nil || !found {
		return nil, found, err
	}
	return &value, true, nil
}

func addStepStatusFacts(facts map[string]string, step peatStepStatus) {
	for key, value := range map[string]string{
		"bottom":        step.Bottom,
		"top":           step.Top,
		"sharedBuffers": step.SharedBuffers,
		"cache":         step.Cache,
		"request":       step.Request,
		"because":       step.Because,
		"at":            step.At,
		"held":          step.Held,
		"heldAt":        step.HeldAt,
		"next":          step.Next,
	} {
		if value != "" {
			facts["step."+key] = value
		}
	}
	if step.MaxConnections != 0 {
		facts["step.maxConnections"] = strconv.FormatInt(step.MaxConnections, 10)
	}
	if step.Cap != 0 {
		facts["step.cap"] = strconv.FormatInt(step.Cap, 10)
	}
}

func addRepointStatusFacts(facts map[string]string, repoint peatRepointStatus) {
	for key, value := range map[string]string{
		"kind":         repoint.Kind,
		"request":      repoint.Request,
		"state":        repoint.State,
		"source":       repoint.Source,
		"at":           repoint.At,
		"fromTimeline": repoint.FromTimeline,
		"toTimeline":   repoint.ToTimeline,
		"lsn":          repoint.LSN,
		"preservedAs":  repoint.PreservedAs,
		"message":      repoint.Message,
	} {
		if value != "" {
			facts["repoint."+key] = value
		}
	}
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
