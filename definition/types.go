// Package definition contains shared types used across the provider definition.
//
// +k8s:openapi-gen=true
package definition

// Parameters declares instance-wide PEAT branch controls.
//
// Parent names an OpenEverest Instance in the same namespace. At is an
// optional PEAT timestamp or log position at which to branch.
type Parameters struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +optional
	Parent string `json:"parent,omitempty"`

	// +kubebuilder:validation:MinLength=1
	// +optional
	At string `json:"at,omitempty"`
}
