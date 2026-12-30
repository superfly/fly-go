package fly

import (
	"strconv"
	"time"
)

type Volume struct {
	ID                   string    `json:"id"`
	Name                 string    `json:"name"`
	State                string    `json:"state"`
	SizeGb               int       `json:"size_gb"`
	Region               string    `json:"region"`
	Zone                 string    `json:"zone"`
	Encrypted            bool      `json:"encrypted"`
	AttachedMachine      *string   `json:"attached_machine_id"`
	AttachedAllocation   *string   `json:"attached_alloc_id"`
	CreatedAt            time.Time `json:"created_at"`
	HostDedicationID     string    `json:"host_dedication_id"`
	RequiredHostFeatures []string  `json:"required_host_features,omitempty"`
	HostFeatures         []string  `json:"host_features,omitempty"`
	SnapshotRetention    int       `json:"snapshot_retention"`
	AutoBackupEnabled    bool      `json:"auto_backup_enabled"`
	HostStatus           string    `json:"host_status,omitempty"`

	// PreferredHostFeaturesMatched reports, on the response to a create that set
	// PreferHostFeatures, whether the chosen host has every preferred feature.
	// It is nil when the create sent no preference or the preference was ignored,
	// and on every other Volume response. It is not stored on the volume.
	PreferredHostFeaturesMatched *bool `json:"preferred_host_features_matched,omitempty"`
}

func (v Volume) IsAttached() bool {
	return v.AttachedMachine != nil || v.AttachedAllocation != nil
}

type CreateVolumeRequest struct {
	Name              string `json:"name"`
	Region            string `json:"region"`
	SizeGb            *int   `json:"size_gb"`
	Encrypted         *bool  `json:"encrypted"`
	RequireUniqueZone *bool  `json:"require_unique_zone"`
	UniqueZoneAppWide *bool  `json:"unique_zone_app_wide"`
	SnapshotRetention *int   `json:"snapshot_retention"`
	AutoBackupEnabled *bool  `json:"auto_backup_enabled"`

	// FSType sets the filesystem of this volume. The valid values are "ext4" and "raw".
	// Not setting the value results in "ext4".
	FSType *string `json:"fstype"`

	// restore from snapshot
	SnapshotID *string `json:"snapshot_id"`
	// fork from remote volume
	SourceVolumeID *string `json:"source_volume_id"`

	// If the volume is going to be attached to a new machine, make the placement logic aware of it
	ComputeRequirements *MachineGuest `json:"compute"`
	ComputeImage        string        `json:"compute_image,omitempty"`

	// PreferHostFeatures ranks eligible hosts that report all of these features
	// first, for this create only. Unlike ComputeRequirements.RequiredHostFeatures
	// it is not stored on the volume, so later migrations ignore it. If no
	// preferred host fits, the volume is placed normally. Forks (SourceVolumeID)
	// accept it too.
	// If the list is invalid (malformed, duplicated or too long) or any feature is
	// not enabled for the organization, the preference is ignored without an error
	// and Volume.PreferredHostFeaturesMatched is nil; otherwise that field reports
	// the outcome.
	PreferHostFeatures []string `json:"prefer_host_features,omitempty"`
}

type UpdateVolumeRequest struct {
	SnapshotRetention *int  `json:"snapshot_retention"`
	AutoBackupEnabled *bool `json:"auto_backup_enabled"`
}

type VolumeSnapshot struct {
	ID            string    `json:"id"`
	Size          int       `json:"size"`
	VolumeSize    int       `json:"volume_size"`
	Digest        string    `json:"digest"`
	CreatedAt     time.Time `json:"created_at"`
	Status        string    `json:"status"`
	RetentionDays *int      `json:"retention_days"`
}

type VolumeSnapshotGql struct {
	ID            string    `json:"id"`
	Size          string    `json:"size"`
	Digest        string    `json:"digest"`
	CreatedAt     time.Time `json:"createdAt"`
	Status        string    `json:"status"`
	RetentionDays *int      `json:"retentionDays"`
}

func NewVolumeSnapshotFrom(v VolumeSnapshotGql) VolumeSnapshot {
	size, _ := strconv.Atoi(v.Size)
	return VolumeSnapshot{
		ID:        v.ID,
		Size:      size,
		Digest:    v.Digest,
		CreatedAt: v.CreatedAt,
		Status:    v.Status,
	}
}
