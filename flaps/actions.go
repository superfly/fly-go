package flaps

//go:generate go run golang.org/x/tools/cmd/stringer@v0.49.0 -type=flapsAction

// flapsAction is used to record actions in traces' attributes.
type flapsAction int

const (
	none flapsAction = iota
	appCreate
	appGet
	machineLaunch
	machineUpdate
	machineStart
	machineWait
	machineStop
	machineRestart
	machineGet
	machineList
	machineDestroy
	machineKill
	machineFindLease
	machineAcquireLease
	machineRefreshLease
	machineReleaseLease
	machineExec
	machinePs
	machineCordon
	machineUncordon
	machineSuspend
	appSecretsList
	appSecretGet
	appSecretSet
	appSecretDelete
	appSecretUpdate
	ipAssignmentList
	ipAssignmentCreate
	ipAssignmentDelete
	secretkeysList
	secretkeyGet
	secretkeySet
	secretkeyGenerate
	secretkeyDelete
	secretkeyEncrypt
	secretkeyDecrypt
	secretkeySign
	secretkeyVerify
	volumeList
	volumeCreate
	volumetUpdate
	volumeGet
	volumeSnapshotCreate
	volumeSnapshotList
	volumeExtend
	volumeDelete
	metadataSet
	metadataGet
	metadataDel
	regionsGet
	placementPost
	certificateList
	certificateCreateACME
	certificateCreateCustom
	certificateGet
	certificateCheck
	certificateDelete
	certificateDeleteACME
	certificateDeleteCustom
	certificateUpdate
	managedPostgresCreate
	managedPostgresGet
	managedPostgresUserCredentialsGet
	managedPostgresList
	managedPostgresPlanList
	managedPostgresDelete
	managedPostgresDatabaseList
	managedPostgresDatabaseCreate
	managedPostgresBackupList
	managedPostgresBackupCreate
	managedPostgresRestore
	managedPostgresFork
	managedPostgresUserList
	managedPostgresUserCreate
	managedPostgresUserUpdate
	managedPostgresUserDelete
	managedPostgresUserRotatePassword
	managedPostgresExtensionList
	managedPostgresExtensionEnable
	managedPostgresExtensionDisable
	managedPostgresAttachmentCreate
	managedPostgresAttachmentDelete
	managedPostgresMaintenanceWindowGet
	managedPostgresMaintenanceWindowUpdate
	managedPostgresRoleList
	managedPostgresRoleMemberList
	managedPostgresUserDatabasesSet
)
