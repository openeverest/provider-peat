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

	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +optional
	Stop string `json:"stop,omitempty"`
}
