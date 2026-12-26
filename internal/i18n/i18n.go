package i18n

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

//go:embed en.json zh-CN.json
var catalogFS embed.FS

// Locale identifies a supported UI language.
type Locale string

const (
	LocaleEN   Locale = "en"
	LocaleZHCN Locale = "zh-CN"
)

// Key identifies a typed localized message entry.
type Key string

const (
	KeyAppName         Key = "app.name"
	KeyAppTagline      Key = "app.tagline"
	KeyNavHome         Key = "nav.home"
	KeyNavManage       Key = "nav.manage"
	KeyNavSessions     Key = "nav.sessions"
	KeyNavServers      Key = "nav.servers"
	KeyNavTerminal     Key = "nav.terminal"
	KeyNavFiles        Key = "nav.files"
	KeyNavMonitor      Key = "nav.monitor"
	KeyNavIdentities   Key = "nav.identities"
	KeyNavSnippets     Key = "nav.snippets"
	KeyNavPortForwards Key = "nav.port_forwards"
	KeyNavSettings     Key = "nav.settings"
	KeyNavMore         Key = "nav.more"

	KeyCommonSave                Key = "common.save"
	KeyCommonCancel              Key = "common.cancel"
	KeyCommonDelete              Key = "common.delete"
	KeyCommonEdit                Key = "common.edit"
	KeyCommonClose               Key = "common.close"
	KeyCommonBack                Key = "common.back"
	KeyCommonRefresh             Key = "common.refresh"
	KeyCommonDismiss             Key = "common.dismiss"
	KeyCommonDuplicate           Key = "common.duplicate"
	KeyCommonCopy                Key = "common.copy"
	KeyCommonConnect             Key = "common.connect"
	KeyCommonDisconnect          Key = "common.disconnect"
	KeyCommonReconnect           Key = "common.reconnect"
	KeyCommonSearch              Key = "common.search"
	KeyCommonAll                 Key = "common.all"
	KeyCommonNone                Key = "common.none"
	KeyCommonReady               Key = "common.ready"
	KeyCommonDefault             Key = "common.default"
	KeyCommonName                Key = "common.name"
	KeyCommonGroup               Key = "common.group"
	KeyCommonComment             Key = "common.comment"
	KeyCommonRevert              Key = "common.revert"
	KeyCommonCreate              Key = "common.create"
	KeyCommonOpen                Key = "common.open"
	KeyCommonStart               Key = "common.start"
	KeyCommonStop                Key = "common.stop"
	KeyCommonRestart             Key = "common.restart"
	KeyCommonSelectAll           Key = "common.select_all"
	KeyCommonDeselectAll         Key = "common.deselect_all"
	KeyCommonNoMatches           Key = "common.no_matches"
	KeyCommonTryAnotherSearch    Key = "common.try_another_search"
	KeyCommonResetFilters        Key = "common.reset_filters"
	KeyCommonSavedCount          Key = "common.saved_count"
	KeyCommonPageUnavailable     Key = "common.page_unavailable"
	KeyCommonPageUnavailableDesc Key = "common.page_unavailable_desc"

	KeyShellSyncOff               Key = "shell.sync_off"
	KeyShellSyncIdle              Key = "shell.sync_idle"
	KeyShellSyncSynced            Key = "shell.sync_synced"
	KeyShellSyncLocked            Key = "shell.sync_locked"
	KeyShellSyncUnreadable        Key = "shell.sync_unreadable"
	KeyShellUpdateAvailable       Key = "shell.update_available"
	KeyShellMCPTagFailed          Key = "shell.mcp_tag_failed"
	KeyShellMCPTagOn              Key = "shell.mcp_tag_on"
	KeyShellMCPTagOff             Key = "shell.mcp_tag_off"
	KeyShellMCPTagApproval        Key = "shell.mcp_tag_approval"
	KeyShellCloseAllSessions      Key = "shell.close_all_sessions"
	KeyShellCloseSelectedSessions Key = "shell.close_selected_sessions"
	KeyShellConfirmCloseTerminal  Key = "shell.confirm_close_terminal"
	KeyShellConfirmCloseSessions  Key = "shell.confirm_close_sessions"
	KeyShellDeselectAll           Key = "shell.deselect_all"
	KeyShellCloseTerminal         Key = "shell.close_terminal"
	KeyShellNoActiveSessions      Key = "shell.no_active_sessions"
	KeyShellNoActiveDesc          Key = "shell.no_active_sessions_desc"
	KeyShellLockTitle             Key = "shell.lock_title"
	KeyShellLockSubDesktop        Key = "shell.lock_subtitle_desktop"
	KeyShellLockRetry             Key = "shell.lock_retry"
	KeyShellLockReason            Key = "shell.lock_reason"
	KeyShellLockSubMobile         Key = "shell.lock_subtitle_mobile"
	KeyShellLockUnlock            Key = "shell.lock_unlock"
	KeyShellLockUnlocking         Key = "shell.lock_unlocking"
	KeyShellLockUnsupported       Key = "shell.lock_unsupported"
	KeyShellLockFailed            Key = "shell.lock_failed"
	KeyShellLockRecoveryNotice    Key = "shell.lock_recovery_notice"
	KeyShellLockDisableContinue   Key = "shell.lock_disable_continue"

	KeyMCPTitle            Key = "mcp.title"
	KeyMCPApprovalPrompt   Key = "mcp.approval_prompt"
	KeyMCPApprovalRequired Key = "mcp.approval_required"
	KeyMCPTargets          Key = "mcp.targets"
	KeyMCPDeny             Key = "mcp.deny"
	KeyMCPAlwaysAllow      Key = "mcp.always_allow"
	KeyMCPApproveHour      Key = "mcp.approve_hour"
	KeyMCPApproveOnce      Key = "mcp.approve_once"

	KeyBackupTitle            Key = "backup.title"
	KeyBackupSyncNow          Key = "backup.sync_now"
	KeyBackupStatusOff        Key = "backup.status.off"
	KeyBackupStatusIdle       Key = "backup.status.idle"
	KeyBackupStatusSyncing    Key = "backup.status.syncing"
	KeyBackupStatusSynced     Key = "backup.status.synced"
	KeyBackupStatusLocked     Key = "backup.status.locked"
	KeyBackupStatusFailed     Key = "backup.status.failed"
	KeyBackupStatusUnreadable Key = "backup.status.unreadable"

	KeyHomeSelectedCount      Key = "home.selected_count"
	KeyHomeCopyAddresses      Key = "home.copy_addresses"
	KeyHomeCopiedCount        Key = "home.copied_count"
	KeyHomeDeletePrompt       Key = "home.delete_prompt"
	KeyHomeDeleteFailed       Key = "home.delete_failed"
	KeyHomeDeletedCount       Key = "home.deleted_count"
	KeyHomeToggleSelection    Key = "home.toggle_selection"
	KeyHomeOpenTerminals      Key = "home.open_terminals"
	KeyServersDeleteSelected  Key = "servers.delete_selected"
	KeyServersConfirmDelete   Key = "servers.confirm_delete"
	KeyServersDeleteOnePrompt Key = "servers.delete_one_prompt"
	KeyServersDeletedOne      Key = "servers.deleted_one"
	KeyServersCopiedAddress   Key = "servers.copied_address"
	KeyServersClearSelection  Key = "servers.clear_selection"

	KeyHomeTitle          Key = "home.title"
	KeyHomeEmpty          Key = "home.empty"
	KeyHomeEmptyTitle     Key = "home.empty_title"
	KeyHomeNewServer      Key = "home.new_server"
	KeyHomeSearchServers  Key = "home.search_servers"
	KeyHomeRefreshAll     Key = "home.refresh_all"
	KeyHomeMonitorOff     Key = "home.monitor_off"
	KeyHomeRefreshing     Key = "home.refreshing"
	KeyHomeLiveCount      Key = "home.live_count"
	KeyHomeNoMatching     Key = "home.no_matching"
	KeyHomeNoMatchingDesc Key = "home.no_matching_desc"
	KeyHomeLiveOffHint    Key = "home.live_off_hint"
	KeyHomeNoCredsHint    Key = "home.no_creds_hint"
	KeyHomeConnecting     Key = "home.connecting"
	KeyHomeNoLiveData     Key = "home.no_live_data"
	KeyHomeEditServer     Key = "home.edit_server"
	KeyHomeOpenTerminal   Key = "home.open_terminal"
	KeyHomeOpenFiles      Key = "home.open_files"
	KeyHomeOpenMonitor    Key = "home.open_monitor"
	KeyHomeInspect        Key = "home.inspect"
	KeyHomeRefreshStatus  Key = "home.refresh_status"
	KeyHomeMoreActions    Key = "home.more_actions"

	KeyInspectorOverview          Key = "inspector.overview"
	KeyInspectorProcesses         Key = "inspector.processes"
	KeyInspectorContainers        Key = "inspector.containers"
	KeyInspectorActivity          Key = "inspector.activity"
	KeyInspectorNoProcesses       Key = "inspector.no_processes"
	KeyInspectorNoProcessesDesc   Key = "inspector.no_processes_desc"
	KeyInspectorRefreshProcesses  Key = "inspector.refresh_processes"
	KeyInspectorNoContainers      Key = "inspector.no_containers"
	KeyInspectorNoContainersDesc  Key = "inspector.no_containers_desc"
	KeyInspectorRefreshContainers Key = "inspector.refresh_containers"
	KeyInspectorNoActivity        Key = "inspector.no_activity"
	KeyInspectorNoActivityDesc    Key = "inspector.no_activity_desc"
	KeyInspectorLoadingContainers Key = "inspector.loading_containers"
	KeyInspectorContainersCount   Key = "inspector.containers_count"
	KeyInspectorClearLogs         Key = "inspector.clear_logs"
	KeyInspectorLogs              Key = "inspector.logs"
	KeyInspectorCopyPID           Key = "inspector.copy_pid"
	KeyInspectorKillTerm          Key = "inspector.kill_term"
	KeyInspectorKillKill          Key = "inspector.kill_kill"

	KeyMonitorTitle       Key = "monitor.title"
	KeyMonitorNoServer    Key = "monitor.no_server"
	KeyMonitorNoServerMsg Key = "monitor.no_server_desc"
	KeyMonitorRefresh     Key = "monitor.refresh"
	KeyMonitorClose       Key = "monitor.close"
	KeyMonitorWaiting     Key = "monitor.waiting"
	KeyMonitorWaitingDesc Key = "monitor.waiting_desc"
	KeyMonitorRefreshNow  Key = "monitor.refresh_now"
	KeyMonitorHostname    Key = "monitor.hostname"
	KeyMonitorOS          Key = "monitor.os"
	KeyMonitorUptime      Key = "monitor.uptime"
	KeyMonitorAddress     Key = "monitor.address"
	KeyMonitorLoad        Key = "monitor.load"

	KeyServersAdd              Key = "servers.add"
	KeyServersImportSSHConfig  Key = "servers.import_ssh_config"
	KeyServersNewServer        Key = "servers.new_server"
	KeyServersEditServer       Key = "servers.edit_server"
	KeyServersEmptyTitle       Key = "servers.empty_title"
	KeyServersEmptyDesc        Key = "servers.empty_desc"
	KeyServersCopySSHCmd       Key = "servers.copy_ssh_cmd"
	KeyServersDiscardPrompt    Key = "servers.discard_prompt"
	KeyServersKeepEditing      Key = "servers.keep_editing"
	KeyServersDiscard          Key = "servers.discard"
	KeyServersAddrPlaceholder  Key = "servers.address_placeholder"
	KeyServersSecGeneral       Key = "servers.section_general"
	KeyServersLabel            Key = "servers.label"
	KeyServersTags             Key = "servers.tags"
	KeyServersSecSSH           Key = "servers.section_ssh"
	KeyServersUsername         Key = "servers.username"
	KeyServersPort             Key = "servers.port"
	KeyServersSecCredentials   Key = "servers.section_credentials"
	KeyServersSignInWith       Key = "servers.sign_in_with"
	KeyServersCredIdentity     Key = "servers.cred_identity"
	KeyServersCredPassword     Key = "servers.cred_password"
	KeyServersCredAgent        Key = "servers.cred_agent"
	KeyServersCredNone         Key = "servers.cred_none"
	KeyServersKeyIdentity      Key = "servers.key_identity"
	KeyServersSelectIdentity   Key = "servers.select_identity"
	KeyServersCopyPublicKey    Key = "servers.copy_public_key"
	KeyServersSecAdvanced      Key = "servers.section_advanced"
	KeyServersSFTPFolder       Key = "servers.sftp_folder"
	KeyServersStartupSnippet   Key = "servers.startup_snippet"
	KeyServersProxyCommand     Key = "servers.proxy_command"
	KeyServersShellIntegration Key = "servers.shell_integration"
	KeyServersShellIntegDesc   Key = "servers.shell_integration_desc"
	KeyServersLastBanner       Key = "servers.last_banner"
	KeyServersEnterAddrToSave  Key = "servers.enter_address_to_save"
	KeyServersImportTitle      Key = "servers.import_title"
	KeyServersImportLead       Key = "servers.import_lead"
	KeyServersImportLoadFile   Key = "servers.import_load_file"
	KeyServersImportPreview    Key = "servers.import_preview"
	KeyServersImportNote       Key = "servers.import_note"
	KeyServersImportSelected   Key = "servers.import_selected"
	KeyServersImportFooterNote Key = "servers.import_footer_note"
	KeyServersImportExists     Key = "servers.import_exists"

	KeyIdentitiesGenEd25519    Key = "identities.generate_ed25519"
	KeyIdentitiesNewKey        Key = "identities.new_key"
	KeyIdentitiesSearch        Key = "identities.search"
	KeyIdentitiesEmptyTitle    Key = "identities.empty_title"
	KeyIdentitiesEmptyDesc     Key = "identities.empty_desc"
	KeyIdentitiesSelectTitle   Key = "identities.select_title"
	KeyIdentitiesSelectDesc    Key = "identities.select_desc"
	KeyIdentitiesDefaultUser   Key = "identities.default_username"
	KeyIdentitiesAuth          Key = "identities.authentication"
	KeyIdentitiesAuthKey       Key = "identities.auth_key"
	KeyIdentitiesAuthAgent     Key = "identities.auth_agent"
	KeyIdentitiesAuth1Password Key = "identities.auth_1password"
	KeyIdentitiesAuthPassword  Key = "identities.auth_password"
	KeyIdentitiesPrivateKey    Key = "identities.private_key"
	KeyIdentitiesReplace       Key = "identities.replace"
	KeyIdentitiesGenKeyBtn     Key = "identities.generate_key_btn"
	KeyIdentitiesLoadKeyFile   Key = "identities.load_key_file"
	KeyIdentitiesKeepExisting  Key = "identities.keep_existing"
	KeyIdentitiesPublicKey     Key = "identities.public_key"
	KeyIdentitiesPassphraseOpt Key = "identities.passphrase_optional"
	KeyIdentitiesNewSSHKey     Key = "identities.new_ssh_key"
	KeyIdentitiesEditIdentity  Key = "identities.edit_identity"
	KeyIdentitiesSecretsLead   Key = "identities.secrets_lead"
	KeyIdentitiesKeygenTitle   Key = "identities.keygen_title"
	KeyIdentitiesKeygenLead    Key = "identities.keygen_lead"
	KeyIdentitiesKeyName       Key = "identities.key_name"
	KeyIdentitiesKeyComment    Key = "identities.key_comment"
	KeyIdentitiesRegenerate    Key = "identities.regenerate"
	KeyIdentitiesSaveToIdent   Key = "identities.save_to_identities"

	KeySnippetsNew         Key = "snippets.new_snippet"
	KeySnippetsEdit        Key = "snippets.edit_snippet"
	KeySnippetsSearch      Key = "snippets.search"
	KeySnippetsEmptyTitle  Key = "snippets.empty_title"
	KeySnippetsEmptyDesc   Key = "snippets.empty_desc"
	KeySnippetsBatchRun    Key = "snippets.batch_run"
	KeySnippetsRunInTerm   Key = "snippets.run_in_terminal"
	KeySnippetsCopyCmd     Key = "snippets.copy_command"
	KeySnippetsCommand     Key = "snippets.command"
	KeySnippetsIcon        Key = "snippets.icon"
	KeySnippetsTargetHosts Key = "snippets.target_hosts"
	KeySnippetsExecResults Key = "snippets.execution_results"
	KeySnippetsLead        Key = "snippets.lead"
	KeySnippetsBatchLead   Key = "snippets.batch_lead"

	KeyForwardsNew          Key = "forwards.new_forward"
	KeyForwardsNewTitle     Key = "forwards.new_port_forward"
	KeyForwardsEditTitle    Key = "forwards.edit_port_forward"
	KeyForwardsSearch       Key = "forwards.search"
	KeyForwardsEmptyTitle   Key = "forwards.empty_title"
	KeyForwardsEmptyDesc    Key = "forwards.empty_desc"
	KeyForwardsOrientation  Key = "forwards.orientation"
	KeyForwardsLocalL       Key = "forwards.local_l"
	KeyForwardsRemoteR      Key = "forwards.remote_r"
	KeyForwardsBindPort     Key = "forwards.bind_port"
	KeyForwardsThrough      Key = "forwards.forward_through"
	KeyForwardsTargetHost   Key = "forwards.target_host"
	KeyForwardsTargetPort   Key = "forwards.target_port"
	KeyForwardsEquivCmd     Key = "forwards.equivalent_cmd"
	KeyForwardsSaveAndStart Key = "forwards.save_and_start"

	KeyTerminalSwitchSession      Key = "terminal.switch_session"
	KeyTerminalDuplicate          Key = "terminal.duplicate"
	KeyTerminalCloseSession       Key = "terminal.close_session"
	KeyTerminalNewSessionOn       Key = "terminal.new_session_on"
	KeyTerminalSmallerText        Key = "terminal.smaller_text"
	KeyTerminalLargerText         Key = "terminal.larger_text"
	KeyTerminalNewTerminal        Key = "terminal.new_terminal"
	KeyTerminalNoSavedServers     Key = "terminal.no_saved_servers"
	KeyTerminalOpenServers        Key = "terminal.open_servers"
	KeyTerminalNoActive           Key = "terminal.no_active"
	KeyTerminalNoActiveDesc       Key = "terminal.no_active_desc"
	KeyTerminalGoToServers        Key = "terminal.go_to_servers"
	KeyTerminalConnClosed         Key = "terminal.connection_closed"
	KeyTerminalOpenInSFTP         Key = "terminal.open_in_sftp"
	KeyTerminalHostKeyChangedTag  Key = "terminal.host_key_changed_tag"
	KeyTerminalMITMTitle          Key = "terminal.mitm_title"
	KeyTerminalSavedFP            Key = "terminal.saved_fingerprint"
	KeyTerminalOfferedFP          Key = "terminal.offered_fingerprint"
	KeyTerminalMITMHelp           Key = "terminal.mitm_help"
	KeyTerminalOpenSettings       Key = "terminal.open_settings"
	KeyTerminalUnknownHostKeyTag  Key = "terminal.unknown_host_key_tag"
	KeyTerminalVerifyFP           Key = "terminal.verify_fingerprint"
	KeyTerminalKeyType            Key = "terminal.key_type"
	KeyTerminalSHA256FP           Key = "terminal.sha256_fingerprint"
	KeyTerminalTrustConnect       Key = "terminal.trust_connect"
	KeyTerminalSnippetsHeader     Key = "terminal.snippets_header"
	KeyTerminalSnippetsEmptyDesc  Key = "terminal.snippets_empty_desc"
	KeyTerminalRun                Key = "terminal.run"
	KeyTerminalInsertOnly         Key = "terminal.insert_without_running"
	KeyTerminalReconnectToRun     Key = "terminal.reconnect_to_run"
	KeyTerminalNewSnippetEllipsis Key = "terminal.new_snippet_ellipsis"

	KeyFilesReplace            Key = "files.replace"
	KeyFilesKeepBoth           Key = "files.keep_both"
	KeyFilesSkip               Key = "files.skip"
	KeyFilesLeftPane           Key = "files.left_pane"
	KeyFilesRightPane          Key = "files.right_pane"
	KeyFilesHiddenFiles        Key = "files.hidden_files"
	KeyFilesNewFolder          Key = "files.new_folder"
	KeyFilesNewFolderEllipsis  Key = "files.new_folder_ellipsis"
	KeyFilesTransfers          Key = "files.transfers"
	KeyFilesFilter             Key = "files.filter"
	KeyFilesConnectHost        Key = "files.connect_host"
	KeyFilesConnectHostDesc    Key = "files.connect_host_desc"
	KeyFilesLocal              Key = "files.local"
	KeyFilesNoServer           Key = "files.no_server"
	KeyFilesShowHidden         Key = "files.show_hidden"
	KeyFilesCopyPath           Key = "files.copy_path"
	KeyFilesOpenTerminalHere   Key = "files.open_terminal_here"
	KeyFilesColName            Key = "files.col_name"
	KeyFilesColModified        Key = "files.col_modified"
	KeyFilesColSize            Key = "files.col_size"
	KeyFilesColKind            Key = "files.col_kind"
	KeyFilesNewFolderPlace     Key = "files.new_folder_placeholder"
	KeyFilesNewNamePlace       Key = "files.new_name_placeholder"
	KeyFilesApplyRename        Key = "files.apply_rename"
	KeyFilesConfirmDelete      Key = "files.confirm_delete"
	KeyFilesEmptyDir           Key = "files.empty_dir"
	KeyFilesCopyToPeer         Key = "files.copy_to_peer"
	KeyFilesEditRemoteFile     Key = "files.edit_remote_file"
	KeyFilesRenameEllipsis     Key = "files.rename_ellipsis"
	KeyFilesDeleteEllipsis     Key = "files.delete_ellipsis"
	KeyFilesHostKeyChanged     Key = "files.host_key_changed"
	KeyFilesVerifySFTPHostKey  Key = "files.verify_sftp_host_key"
	KeyFilesCopiedPath         Key = "files.copied_path"
	KeyFilesDeletePrompt       Key = "files.delete_prompt"
	KeyFilesMITMDetail         Key = "files.mitm_detail"
	KeyFilesNoTransfers        Key = "files.no_transfers"
	KeyFilesRetry              Key = "files.retry"
	KeyFilesTransferQueueCount Key = "files.transfer_queue_count"
	KeyFilesQueueIdle          Key = "files.queue_idle"
	KeyFilesQueueSomeFailed    Key = "files.queue_some_failed"
	KeyFilesQueueAllDone       Key = "files.queue_all_done"
	KeyFilesClearFinished      Key = "files.clear_finished"
	KeyFilesStatusWaiting      Key = "files.status_waiting"
	KeyFilesStatusDone         Key = "files.status_done"
	KeyFilesStatusCancelled    Key = "files.status_cancelled"
	KeyFilesStatusFailed       Key = "files.status_failed"
	KeyFilesRemoteEditorTitle  Key = "files.remote_editor_title"
	KeyFilesEditorModified     Key = "files.editor_modified"
	KeyFilesEditorLoading      Key = "files.editor_loading"
	KeyFilesEditorPlaceholder  Key = "files.editor_placeholder"
	KeyFilesEditorClose        Key = "files.editor_close"
	KeyFilesEditorSaving       Key = "files.editor_saving"
	KeyFilesEditorSaveFile     Key = "files.editor_save_file"
	KeyFilesEditorSavingHUD    Key = "files.editor_saving_hud"

	KeyFilesActions               Key = "files.actions"
	KeyFilesGoToFolderEllipsis    Key = "files.go_to_folder_ellipsis"
	KeyFilesGoToFolderTitle       Key = "files.go_to_folder_title"
	KeyFilesGoToFolderPlaceholder Key = "files.go_to_folder_placeholder"
	KeyFilesGoToTerminalFolder    Key = "files.go_to_terminal_folder"
	KeyFilesShowInFinder          Key = "files.show_in_finder"
	KeyFilesUploadFiles           Key = "files.upload_files"
	KeyFilesPasteFiles            Key = "files.paste_files"
	KeyFilesCopyTo                Key = "files.copy_to"
	KeyFilesCopyCountTo           Key = "files.copy_count_to"
	KeyFilesCollisionPolicy       Key = "files.collision_policy"
	KeyFilesCollisionAsk          Key = "files.collision_ask"
	KeyFilesOK                    Key = "files.ok"

	KeyServersImportParsedCount     Key = "servers.import_parsed_count"
	KeyServersImportPassphraseReq   Key = "servers.import_passphrase_required"
	KeyServersImportEmpty           Key = "servers.import_empty"
	KeyServersImportParseFailed     Key = "servers.import_parse_failed"
	KeyServersImportNoHosts         Key = "servers.import_no_hosts"
	KeyServersImportSelectOne       Key = "servers.import_select_one"
	KeyServersImportFailed          Key = "servers.import_failed"
	KeyServersImportedCount         Key = "servers.imported_count"
	KeyServersImportedLinked        Key = "servers.imported_linked"
	KeyServersImportedEncryptedNote Key = "servers.imported_encrypted_note"

	KeyIdentitiesServerCountOne        Key = "identities.server_count_one"
	KeyIdentitiesServerCountMany       Key = "identities.server_count_many"
	KeyIdentitiesUnused                Key = "identities.unused"
	KeyIdentitiesUsedBy                Key = "identities.used_by"
	KeyIdentitiesUsedByMore            Key = "identities.used_by_more"
	KeyIdentitiesEditInSheet           Key = "identities.edit_in_sheet"
	KeyIdentitiesCopiedPubKey          Key = "identities.copied_public_key"
	KeyIdentitiesAgentHelp             Key = "identities.agent_help"
	KeyIdentitiesPasswordWriteOnly     Key = "identities.password_write_only"
	KeyIdentitiesPasswordPlaceholder   Key = "identities.password_placeholder"
	KeyIdentitiesPrivKeyWriteOnly      Key = "identities.priv_key_write_only"
	KeyIdentitiesAlgoPrivKeyWriteOnly  Key = "identities.algo_priv_key_write_only"
	KeyIdentitiesPrivKeyPEM            Key = "identities.priv_key_pem"
	KeyIdentitiesNewEd25519Sealed      Key = "identities.new_ed25519_sealed"
	KeyIdentitiesEd25519SealedReady    Key = "identities.ed25519_sealed_ready"
	KeyIdentitiesPrivKeySealed         Key = "identities.priv_key_sealed"
	KeyIdentitiesPrivKeyPlaceholder    Key = "identities.priv_key_placeholder"
	KeyIdentitiesPublicKeyAuth         Key = "identities.public_key_auth"
	KeyIdentitiesPassphrasePlaceholder Key = "identities.passphrase_placeholder"
	KeyIdentitiesCommentPlaceholder    Key = "identities.comment_placeholder"
	KeyIdentitiesCredentialType        Key = "identities.credential_type"
	KeyIdentitiesPassOrPhraseWriteOnly Key = "identities.pass_or_phrase_write_only"
	KeyIdentitiesSecretPlaceholder     Key = "identities.secret_placeholder"
	KeyIdentitiesPrivKeyStored         Key = "identities.priv_key_stored"
	KeyIdentitiesPasswordStored        Key = "identities.password_stored"
	KeyIdentitiesKeyPair               Key = "identities.key_pair"
	KeyIdentitiesNoCredentials         Key = "identities.no_credentials"
	KeyIdentitiesKeygenToast           Key = "identities.keygen_toast"
	KeyIdentitiesLoadedKeyToast        Key = "identities.loaded_key_toast"
	KeyIdentitiesSavedToast            Key = "identities.saved_toast"
	KeyIdentitiesDuplicatedToast       Key = "identities.duplicated_toast"
	KeyIdentitiesDeletedToast          Key = "identities.deleted_toast"

	KeyInspectorSys               Key = "inspector.sys"
	KeyInspectorUser              Key = "inspector.user"
	KeyInspectorIOWait            Key = "inspector.io_wait"
	KeyInspectorNice              Key = "inspector.nice"
	KeyInspectorCores             Key = "inspector.cores"
	KeyInspectorIdle              Key = "inspector.idle"
	KeyInspectorLoad              Key = "inspector.load"
	KeyInspectorFree              Key = "inspector.free"
	KeyInspectorUsed              Key = "inspector.used"
	KeyInspectorCache             Key = "inspector.cache"
	KeyInspectorSwap              Key = "inspector.swap"
	KeyInspectorRetrans           Key = "inspector.retrans"
	KeyInspectorActive            Key = "inspector.active"
	KeyInspectorPassive           Key = "inspector.passive"
	KeyInspectorFails             Key = "inspector.fails"
	KeyInspectorVirtualIfaces     Key = "inspector.virtual_interfaces"
	KeyInspectorMountUsedFree     Key = "inspector.mount_used_free"
	KeyInspectorDiskIO            Key = "inspector.disk_io"
	KeyInspectorIOSpeed           Key = "inspector.io_speed"
	KeyInspectorIOTotal           Key = "inspector.io_total"
	KeyInspectorIOWaitCol         Key = "inspector.io_wait_col"
	KeyInspectorNoTelemetry       Key = "inspector.no_telemetry"
	KeyInspectorNoTelemetryDesc   Key = "inspector.no_telemetry_desc"
	KeyInspectorLoadingProcesses  Key = "inspector.loading_processes"
	KeyInspectorTopProcesses      Key = "inspector.top_processes"
	KeyInspectorConfirmKillPrompt Key = "inspector.confirm_kill_prompt"
	KeyInspectorConfirmKill       Key = "inspector.confirm_kill"
	KeyInspectorColProcess        Key = "inspector.col_process"
	KeyInspectorColCPU            Key = "inspector.col_cpu"
	KeyInspectorColMem            Key = "inspector.col_mem"
	KeyInspectorLogsFor           Key = "inspector.logs_for"
	KeyInspectorShell             Key = "inspector.shell"
	KeyInspectorFollowLogs        Key = "inspector.follow_logs"
	KeyInspectorInvalidContainer  Key = "inspector.invalid_container"
	KeyInspectorBlockIO           Key = "inspector.block_io"
	KeyInspectorNetIO             Key = "inspector.net_io"
	KeyInspectorMetricsUpdated    Key = "inspector.metrics_updated"
	KeyInspectorMetricsFailed     Key = "inspector.metrics_failed"
	KeyInspectorCopiedPID         Key = "inspector.copied_pid"
	KeyInspectorSentSignal        Key = "inspector.sent_signal"
	KeyInspectorNoLogs            Key = "inspector.no_logs"
	KeyShellDuplicateTerminal     Key = "shell.duplicate_terminal"
	KeyShellCloseSession          Key = "shell.close_session"
	KeyShellHideSidebar           Key = "shell.hide_sidebar"
	KeyShellShowSidebar           Key = "shell.show_sidebar"
	KeyShellSettingsTooltip       Key = "shell.settings_tooltip"
	KeyShellOpenTerminalsTitle    Key = "shell.open_terminals_title"
	KeyShellSearchServers         Key = "shell.search_servers"
	KeyShellOpenTerminalsCount    Key = "shell.open_terminals_count"
	KeyShellOpenTerminalsOne      Key = "shell.open_terminals_one"
	KeyMenuAbout                  Key = "menu.about"
	KeyMenuCheckUpdates           Key = "menu.check_updates"
	KeyMenuSettings               Key = "menu.settings"
	KeyMenuBackup                 Key = "menu.backup"
	KeyMenuMCP                    Key = "menu.mcp"
	KeyMenuServices               Key = "menu.services"
	KeyMenuHide                   Key = "menu.hide"
	KeyMenuHideOthers             Key = "menu.hide_others"
	KeyMenuShowAll                Key = "menu.show_all"
	KeyMenuQuit                   Key = "menu.quit"
	KeyMenuFile                   Key = "menu.file"
	KeyMenuNewServer              Key = "menu.new_server"
	KeyMenuOpenTerminals          Key = "menu.open_terminals"
	KeyMenuNewLocalTerminal       Key = "menu.new_local_terminal"
	KeyMenuCloseWindow            Key = "menu.close_window"
	KeyMenuEdit                   Key = "menu.edit"
	KeyMenuUndo                   Key = "menu.undo"
	KeyMenuRedo                   Key = "menu.redo"
	KeyMenuCut                    Key = "menu.cut"
	KeyMenuCopy                   Key = "menu.copy"
	KeyMenuPaste                  Key = "menu.paste"
	KeyMenuSelectAll              Key = "menu.select_all"
	KeyMenuFind                   Key = "menu.find"
	KeyMenuView                   Key = "menu.view"
	KeyMenuToggleSidebar          Key = "menu.toggle_sidebar"
	KeyMenuHome                   Key = "menu.home"
	KeyMenuServers                Key = "menu.servers"
	KeyMenuIdentities             Key = "menu.identities"
	KeyMenuSnippets               Key = "menu.snippets"
	KeyMenuPortForward            Key = "menu.port_forward"
	KeyMenuToggleFullScreen       Key = "menu.toggle_full_screen"
	KeyMenuSnippetPanel           Key = "menu.snippet_panel"
	KeyMenuWindow                 Key = "menu.window"
	KeyMenuMinimize               Key = "menu.minimize"
	KeyMenuZoom                   Key = "menu.zoom"
	KeyMenuMainWindow             Key = "menu.main_window"
	KeyMenuBringAllToFront        Key = "menu.bring_all_to_front"
)

var (
	// ErrUnsupportedLocale indicates a requested locale tag is not shipped.
	ErrUnsupportedLocale = errors.New("i18n: unsupported locale")
	// ErrMissingKey indicates a catalog does not define the requested message key.
	ErrMissingKey = errors.New("i18n: missing translation key")
)

// Catalog holds immutable localized message tables and active locale selection.
type Catalog struct {
	mu       sync.RWMutex
	active   Locale
	messages map[Locale]map[Key]string
}

var defaultCatalog = mustLoadDefault()

func mustLoadDefault() *Catalog {
	c, err := NewCatalog()
	if err != nil {
		panic(fmt.Sprintf("i18n: failed to load embedded catalogs: %v", err))
	}
	return c
}

// NewCatalog loads and validates embedded English and Simplified Chinese catalogs.
func NewCatalog() (*Catalog, error) {
	files := map[Locale]string{
		LocaleEN:   "en.json",
		LocaleZHCN: "zh-CN.json",
	}
	msgs := make(map[Locale]map[Key]string, len(files))
	for loc, file := range files {
		raw, err := catalogFS.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("i18n: read %s: %w", file, err)
		}
		var parsed map[string]string
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, fmt.Errorf("i18n: parse %s: %w", file, err)
		}
		m := make(map[Key]string, len(parsed))
		for k, v := range parsed {
			if strings.TrimSpace(v) == "" {
				return nil, fmt.Errorf("i18n: %s has empty translation for key %q", file, k)
			}
			m[Key(k)] = v
		}
		msgs[loc] = m
	}
	return &Catalog{
		active:   LocaleEN,
		messages: msgs,
	}, nil
}

// SupportedLocales returns all shipped locales in deterministic order.
func SupportedLocales() []Locale {
	return []Locale{LocaleEN, LocaleZHCN}
}

// ParseLocale normalizes common BCP 47 tags (e.g. "zh", "zh-Hans", "zh_CN", "en-US")
// into a supported Locale, failing fast on unsupported tags.
func ParseLocale(tag string) (Locale, error) {
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(tag), "_", "-"))
	switch {
	case norm == "en" || strings.HasPrefix(norm, "en-"):
		return LocaleEN, nil
	case norm == "zh" || norm == "zh-cn" || norm == "zh-hans" || strings.HasPrefix(norm, "zh-hans-") || strings.HasPrefix(norm, "zh-sg"):
		return LocaleZHCN, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrUnsupportedLocale, tag)
	}
}

// Locale returns the currently active locale.
func (c *Catalog) Locale() Locale {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.active
}

// SetLocale switches the active locale after validating it.
func (c *Catalog) SetLocale(loc Locale) error {
	if _, ok := c.messages[loc]; !ok {
		return fmt.Errorf("%w: %q", ErrUnsupportedLocale, loc)
	}
	c.mu.Lock()
	c.active = loc
	c.mu.Unlock()
	return nil
}

// Lookup retrieves the message for key in the specified locale, returning an error
// if either locale or key is missing (zero silent fallback).
func (c *Catalog) Lookup(loc Locale, key Key) (string, error) {
	table, ok := c.messages[loc]
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrUnsupportedLocale, loc)
	}
	val, ok := table[key]
	if !ok {
		return "", fmt.Errorf("%w: %q in locale %q", ErrMissingKey, key, loc)
	}
	return val, nil
}

// Keys returns all sorted message keys defined for loc.
func (c *Catalog) Keys(loc Locale) ([]Key, error) {
	table, ok := c.messages[loc]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedLocale, loc)
	}
	keys := make([]Key, 0, len(table))
	for k := range table {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys, nil
}

// T returns the localized string for key in the active locale.
// Panics on an unknown typed key so missing catalog entries are caught immediately.
func (c *Catalog) T(key Key) string {
	loc := c.Locale()
	msg, err := c.Lookup(loc, key)
	if err != nil {
		panic(err.Error())
	}
	return msg
}

// Tf formats the localized template for key in the active locale using fmt.Sprintf.
func (c *Catalog) Tf(key Key, args ...any) string {
	return fmt.Sprintf(c.T(key), args...)
}

// Default returns the process-wide default Catalog.
func Default() *Catalog { return defaultCatalog }

// SetLocale sets the active locale on the default Catalog.
func SetLocale(loc Locale) error { return defaultCatalog.SetLocale(loc) }

// CurrentLocale returns the active locale on the default Catalog.
func CurrentLocale() Locale { return defaultCatalog.Locale() }

// T looks up key in the default Catalog.
func T(key Key) string { return defaultCatalog.T(key) }

// Tf formats key in the default Catalog.
func Tf(key Key, args ...any) string { return defaultCatalog.Tf(key, args...) }

const (
	KeyTerminalSmallerTextTooltip      Key = "terminal.smaller_text_tooltip"
	KeyTerminalLargerTextTooltip       Key = "terminal.larger_text_tooltip"
	KeyTerminalSnippetsTooltip         Key = "terminal.snippets_tooltip"
	KeyTerminalShellExited             Key = "terminal.shell_exited"
	KeyTerminalNewShell                Key = "terminal.new_shell"
	KeyTerminalUntitled                Key = "terminal.untitled"
	KeyTerminalOptional                Key = "terminal.optional"
	KeyTerminalEditSnippetEllipsis     Key = "terminal.edit_snippet_ellipsis"
	KeyTerminalBatchRunEllipsis        Key = "terminal.batch_run_ellipsis"
	KeyTerminalDeleteSnippetEllipsis   Key = "terminal.delete_snippet_ellipsis"
	KeyTerminalCopiedSnippet           Key = "terminal.copied_snippet"
	KeyTerminalDeleteThisSnippet       Key = "terminal.delete_this_snippet"
	KeyTerminalDeleteNamedSnippet      Key = "terminal.delete_named_snippet"
	KeyTerminalCommandRequired         Key = "terminal.command_required"
	KeyTerminalFindEllipsis            Key = "terminal.find_ellipsis"
	KeyTerminalFind                    Key = "terminal.find"
	KeyTerminalFindPlaceholder         Key = "terminal.find_placeholder"
	KeyTerminalFindPrevious            Key = "terminal.find_previous"
	KeyTerminalFindNext                Key = "terminal.find_next"
	KeyTerminalFindClose               Key = "terminal.find_close"
	KeyTerminalQuickConnect            Key = "terminal.quick_connect"
	KeyTerminalOpenLocalTerminal       Key = "terminal.open_local_terminal"
	KeyTerminalReconnectSnippet        Key = "terminal.reconnect_snippet"
	KeyTerminalAddServerFirst          Key = "terminal.add_server_first"
	KeyTerminalBatchSearchPlaceholder  Key = "terminal.batch_search_placeholder"
	KeyTerminalSelectMatches           Key = "terminal.select_matches"
	KeyTerminalShowAll                 Key = "terminal.show_all"
	KeyTerminalClearAll                Key = "terminal.clear_all"
	KeyTerminalSelectAtLeastOne        Key = "terminal.select_at_least_one"
	KeyTerminalBatchChanged            Key = "terminal.batch_changed"
	KeyTerminalBatchStopCloseQ         Key = "terminal.batch_stop_close_q"
	KeyTerminalKeepOpen                Key = "terminal.keep_open"
	KeyTerminalStopAndClose            Key = "terminal.stop_and_close"
	KeyTerminalBatchRunning            Key = "terminal.batch_running"
	KeyTerminalBatchWaiting            Key = "terminal.batch_waiting"
	KeyTerminalBatchError              Key = "terminal.batch_error"
	KeyTerminalBatchCanceled           Key = "terminal.batch_canceled"
	KeyTerminalBatchExitCode           Key = "terminal.batch_exit_code"
	KeyTerminalBatchTruncated          Key = "terminal.batch_truncated"
	KeyTerminalBatchFinishedFmt        Key = "terminal.batch_finished_fmt"
	KeyTerminalBatchSucceededFmt       Key = "terminal.batch_succeeded_fmt"
	KeyTerminalBatchSelectedFmt        Key = "terminal.batch_selected_fmt"
	KeyTerminalBatchSelectedHiddenFmt  Key = "terminal.batch_selected_hidden_fmt"
	KeyTerminalExecuteBatch            Key = "terminal.execute_batch"
	KeyTerminalBatchMayContinue        Key = "terminal.batch_may_continue"
	KeyTerminalReconnectAttemptsFailed Key = "terminal.reconnect_attempts_failed"
	KeyTerminalReconnectInFmt          Key = "terminal.reconnect_in_fmt"
	KeyTerminalSessionEndedFmt         Key = "terminal.session_ended_fmt"
	KeyTerminalSessionEndedZero        Key = "terminal.session_ended_zero"
	KeyTerminalPasteConfirmTitle       Key = "terminal.paste_confirm_title"
	KeyTerminalPasteConfirmBody        Key = "terminal.paste_confirm_body"
	KeyTerminalPasteTruncated          Key = "terminal.paste_truncated"
	KeyTerminalPasteAction             Key = "terminal.paste_action"
	// Settings workspace category tree, search, live preview, and keyboard reference keys.
	KeySettingsSectionApp                Key = "settings.section.app"
	KeySettingsSectionTerminal           Key = "settings.section.terminal"
	KeySettingsSearchPrompt              Key = "settings.search.prompt"
	KeySettingsSearchResults             Key = "settings.search.results"
	KeySettingsSearchEmptyTitle          Key = "settings.search.empty.title"
	KeySettingsSearchEmptyHint           Key = "settings.search.empty.hint"
	KeySettingsActionOpen                Key = "settings.action.open"
	KeySettingsActionReset               Key = "settings.action.reset"
	KeySettingsActionResetDefault        Key = "settings.action.reset_default"
	KeySettingsActionResetAll            Key = "settings.action.reset_all"
	KeySettingsActionClearSearch         Key = "settings.action.clear_search"
	KeySettingsActionDecrease            Key = "settings.action.decrease"
	KeySettingsActionIncrease            Key = "settings.action.increase"
	KeySettingsBadgeReadOnly             Key = "settings.badge.read_only"
	KeySettingsBadgeDefault              Key = "settings.badge.default"
	KeySettingsBadgeCustom               Key = "settings.badge.custom"
	KeySettingsNoteNewSession            Key = "settings.note.new_session"
	KeySettingsPreviewTitle              Key = "settings.preview.title"
	KeySettingsPreviewSubtitle           Key = "settings.preview.subtitle"
	KeySettingsPreviewSampleNote         Key = "settings.preview.sample_note"
	KeySettingsPreviewSelectionSample    Key = "settings.preview.selection_sample"
	KeySettingsPreviewPalette            Key = "settings.preview.palette"
	KeySettingsCategoryGeneral           Key = "settings.category.general"
	KeySettingsCategoryConnection        Key = "settings.category.connection"
	KeySettingsCategoryBackup            Key = "settings.category.backup"
	KeySettingsCategoryMCP               Key = "settings.category.mcp"
	KeySettingsCategoryText              Key = "settings.category.text"
	KeySettingsCategoryColors            Key = "settings.category.colors"
	KeySettingsCategoryCursor            Key = "settings.category.cursor"
	KeySettingsCategoryWindow            Key = "settings.category.window"
	KeySettingsCategoryInput             Key = "settings.category.input"
	KeySettingsCategoryKeyboard          Key = "settings.category.keyboard"
	KeySettingsCategoryAdvanced          Key = "settings.category.advanced"
	KeySettingsCategoryAbout             Key = "settings.category.about"
	KeySettingsMobileTerminalFiles       Key = "settings.mobile.terminal_files"
	KeySettingsMobileMonitorSecurity     Key = "settings.mobile.monitor_security"
	KeySettingsMobileSSHKnownHosts       Key = "settings.mobile.ssh_known_hosts"
	KeySettingsMobileMCPApprovals        Key = "settings.mobile.mcp_approvals"
	KeySettingsGroupSoftwareUpdates      Key = "settings.group.software_updates"
	KeySettingsKeyboardShortcutsReadonly Key = "settings.keyboard.shortcuts_readonly"
	KeySettingsKeyboardShortcutsDesc     Key = "settings.keyboard.shortcuts_desc"
	KeySettingsKeyboardOptionAsAlt       Key = "settings.keyboard.option_as_alt"
	KeySettingsShortcutCopy              Key = "settings.shortcut.copy"
	KeySettingsShortcutPaste             Key = "settings.shortcut.paste"
	KeySettingsShortcutSelectAll         Key = "settings.shortcut.select_all"
	KeySettingsShortcutClear             Key = "settings.shortcut.clear"
	KeySettingsShortcutZoomIn            Key = "settings.shortcut.zoom_in"
	KeySettingsShortcutZoomOut           Key = "settings.shortcut.zoom_out"
	KeySettingsShortcutZoomReset         Key = "settings.shortcut.zoom_reset"
	KeySettingsShortcutScrollPageUp      Key = "settings.shortcut.scroll_page_up"
	KeySettingsShortcutScrollPageDown    Key = "settings.shortcut.scroll_page_down"
	KeySettingsShortcutScrollTop         Key = "settings.shortcut.scroll_top"
	KeySettingsShortcutScrollBottom      Key = "settings.shortcut.scroll_bottom"
)
