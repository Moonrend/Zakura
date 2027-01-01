// Package control contains the Runner's authenticated Hub notifications.
package control

type Settings struct {
	AutoUpdate bool   `json:"autoUpdate"`
	Device     string `json:"device,omitempty"`
	Team       string `json:"team,omitempty"`
	CreatedBy  string `json:"createdBy,omitempty"`
}
