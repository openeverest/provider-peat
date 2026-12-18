// Package definition contains shared types used across the provider definition.
//
// +k8s:openapi-gen=true
package definition

// Parameters declares instance-wide PEAT lifecycle controls.
//
// Parent names an OpenEverest Instance in the same namespace. At is an
// optional PEAT timestamp or log position at which to branch. IdleAfter
// overrides the Platform's compute idle timeout for this Database. Closed
// keeps the database asleep and unavailable. Stop is a one-shot request token;
// a new value asks PEAT to stop again. ReplicaOf creates a read replica from
// the named same-namespace primary.
type Parameters struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +optional
	Parent string `json:"parent,omitempty"`

	// +kubebuilder:validation:MinLength=1
	// +optional
	At string `json:"at,omitempty"`

	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +optional
	ReplicaOf string `json:"replicaOf,omitempty"`

	// +kubebuilder:validation:Pattern=`^[0-9]+(s|m|h|d)$`
	// +optional
	IdleAfter string `json:"idleAfter,omitempty"`

	// +optional
	Closed bool `json:"closed,omitempty"`

	// Pooled enables PEAT's transaction-pooled PostgreSQL address.
	// +optional
	Pooled bool `json:"pooled,omitempty"`

	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +optional
	Stop string `json:"stop,omitempty"`

	// KeepOldFor controls how long PEAT keeps the old stopped copy after a
	// successful PostgreSQL major version move.
	// +kubebuilder:validation:Pattern=`^[0-9]+(s|m|h|d)$`
	// +optional
	KeepOldFor string `json:"keepOldFor,omitempty"`

	// +kubebuilder:validation:Enum=counts;full
	// +optional
	MoveVerify string `json:"moveVerify,omitempty"`

	// RehearseMove asks PEAT to copy and compare a newer PostgreSQL version
	// without switching. Its format is <version> or <version>@<unique-token>.
	// +kubebuilder:validation:Pattern=`^[0-9]+(@.+)?$`
	// +kubebuilder:validation:MaxLength=253
	// +optional
	RehearseMove string `json:"rehearseMove,omitempty"`

	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +optional
	RetryMove string `json:"retryMove,omitempty"`

	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +optional
	MoveBack string `json:"moveBack,omitempty"`

	// Rollover requests a warm replacement of the running compute. Reusing a
	// token is idempotent; changing it asks PEAT again.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +optional
	Rollover string `json:"rollover,omitempty"`

	// RolloverAutomatic controls PEAT's automatic release, resize and step
	// rollovers. Nil leaves PEAT's Platform default unchanged.
	// +optional
	RolloverAutomatic *bool `json:"rolloverAutomatic,omitempty"`

	// AutoscaleMin and AutoscaleMax define PEAT's vertical memory bounds.
	// They must be provided together.
	// +optional
	AutoscaleMin string `json:"autoscaleMin,omitempty"`

	// +optional
	AutoscaleMax string `json:"autoscaleMax,omitempty"`

	// Reset asks PEAT to put a child Database back to its parent's current
	// head. The value is an idempotent request token.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +optional
	Reset string `json:"reset,omitempty"`

	// Restore asks PEAT to replace the existing Database's state in place.
	// +optional
	Restore *RestoreRequest `json:"restore,omitempty"`
}

// RestoreRequest describes one idempotent PEAT in-place restore.
type RestoreRequest struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	ID string `json:"id"`

	// Source is this Instance or a Database preserved by one of its earlier
	// in-place restores.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Source string `json:"source"`

	// At is required when Source is this Instance.
	// +kubebuilder:validation:MinLength=1
	// +optional
	At string `json:"at,omitempty"`

	// PreserveAs keeps the state being replaced under this Database name.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +optional
	PreserveAs string `json:"preserveAs,omitempty"`
}
