# API Reference

*Reference — every field of every custom resource, generated from the Go types. Look things up here; it does not teach.*

## Packages
- [ha.homeassistant.io/v1](#hahomeassistantiov1)
- [ha.homeassistant.io/v1alpha1](#hahomeassistantiov1alpha1)


## ha.homeassistant.io/v1

Package v1 contains API Schema definitions for the ha v1 API group.

### Resource Types
- [HomeAssistant](#homeassistant)
- [HomeAssistantArea](#homeassistantarea)
- [HomeAssistantAreaList](#homeassistantarealist)
- [HomeAssistantAutomation](#homeassistantautomation)
- [HomeAssistantAutomationList](#homeassistantautomationlist)
- [HomeAssistantCommunityRepository](#homeassistantcommunityrepository)
- [HomeAssistantCommunityRepositoryList](#homeassistantcommunityrepositorylist)
- [HomeAssistantConfiguration](#homeassistantconfiguration)
- [HomeAssistantConfigurationList](#homeassistantconfigurationlist)
- [HomeAssistantFloor](#homeassistantfloor)
- [HomeAssistantFloorList](#homeassistantfloorlist)
- [HomeAssistantIntegration](#homeassistantintegration)
- [HomeAssistantIntegrationList](#homeassistantintegrationlist)
- [HomeAssistantLabel](#homeassistantlabel)
- [HomeAssistantLabelList](#homeassistantlabellist)
- [HomeAssistantList](#homeassistantlist)
- [HomeAssistantScene](#homeassistantscene)
- [HomeAssistantSceneList](#homeassistantscenelist)
- [HomeAssistantScript](#homeassistantscript)
- [HomeAssistantScriptList](#homeassistantscriptlist)
- [HomeAssistantSecrets](#homeassistantsecrets)
- [HomeAssistantSecretsList](#homeassistantsecretslist)



#### AdditionalVolumesSpec



AdditionalVolumesSpec defines additional volumes for the Home Assistant pod.



_Appears in:_
- [HomeAssistantSpec](#homeassistantspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `volumes` _[Volume](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#volume-v1-core) array_ | Volumes defines Kubernetes volumes to attach to the Home Assistant pod. |  | Optional: \{\} <br /> |
| `volumeMounts` _[VolumeMount](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#volumemount-v1-core) array_ | VolumeMounts defines mounts for the main Home Assistant container. Each<br />name must match an entry in Volumes. |  | Optional: \{\} <br /> |


#### AlphaSpec



AlphaSpec groups experimental fields that are not yet stable enough for the
top-level spec. See spec.alpha.* lifecycle: alpha (opt-in,
default false) -> stable default false -> stable default true -> mandatory.



_Appears in:_
- [HomeAssistantSpec](#homeassistantspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `migrationRestore` _[MigrationRestoreAlphaSpec](#migrationrestorealphaspec)_ | MigrationRestore enables the experimental, guarded preparation of this<br />otherwise new Home Assistant instance for a migration restore. It defaults<br />to false and cannot start the workload until a matching migration records<br />both restore and source-stop approvals. |  | Optional: \{\} <br /> |
| `networkPolicy` _[NetworkPolicyAlphaSpec](#networkpolicyalphaspec)_ | NetworkPolicy controls whether the operator creates a NetworkPolicy<br />restricting ingress to the Home Assistant pod. |  | Optional: \{\} <br /> |
| `devices` _[DevicePassthroughEntry](#devicepassthroughentry) array_ | Devices declares host device nodes (e.g. /dev/ttyACM0 for a Zigbee/<br />Z-Wave USB coordinator) to mount into the Home Assistant container.<br />Each entry is mounted via a hostPath volume typed as a character<br />device. Because Kubernetes does not allow arbitrary host devices in the<br />container's device cgroup, declaring at least one entry sets<br />privileged: true on the main Home Assistant container. This starts in<br />spec.alpha until it stabilizes. This does not affect where the pod is<br />scheduled — the declared device(s) must already exist on whichever node<br />the pod lands on (see node pinning, a separate capability) for this to<br />be useful. |  | Optional: \{\} <br /> |
| `tls` _[RemovedNativeTLSSpec](#removednativetlsspec)_ | TLS is retained only so removed native TLS declarations produce an<br />actionable validation error instead of being silently pruned. |  | Optional: \{\} <br /> |


#### AutomationAction



AutomationAction defines an action to be executed by the automation
This is a flexible structure that accepts any valid Home Assistant action configuration



_Appears in:_
- [HomeAssistantAutomationSpec](#homeassistantautomationspec)



#### AutomationCondition



AutomationCondition defines a condition that must be met for the automation to execute
This is a flexible structure that accepts any valid Home Assistant condition configuration



_Appears in:_
- [HomeAssistantAutomationSpec](#homeassistantautomationspec)



#### AutomationMode

_Underlying type:_ _string_

AutomationMode defines how the automation should behave when triggered again while already running

_Validation:_
- Enum: [single restart queued parallel]

_Appears in:_
- [HomeAssistantAutomationSpec](#homeassistantautomationspec)

| Field | Description |
| --- | --- |
| `single` | AutomationModeSingle - Do not start a new run, issue a warning<br /> |
| `restart` | AutomationModeRestart - Stop previous runs and start a new one<br /> |
| `queued` | AutomationModeQueued - Queue runs in order, sequential execution guaranteed<br /> |
| `parallel` | AutomationModeParallel - Launch independent concurrent runs<br /> |


#### AutomationTrigger



AutomationTrigger defines an event that will trigger the automation
This is a flexible structure that accepts any valid Home Assistant trigger configuration



_Appears in:_
- [HomeAssistantAutomationSpec](#homeassistantautomationspec)



#### BackupAgentStatus







_Appears in:_
- [BackupStatus](#backupstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `id` _string_ |  |  |  |
| `name` _string_ |  |  |  |


#### BackupAttemptStatus







_Appears in:_
- [BackupStatus](#backupstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `source` _string_ |  |  |  |
| `requestID` _string_ |  |  |  |
| `backupID` _string_ |  |  |  |
| `outcome` _string_ |  |  |  |
| `completedAt` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ |  |  |  |
| `locations` _[BackupLocationStatus](#backuplocationstatus) array_ |  |  |  |


#### BackupLocationStatus







_Appears in:_
- [BackupAttemptStatus](#backupattemptstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `id` _string_ |  |  |  |
| `outcome` _string_ |  |  |  |


#### BackupRequestStatus







_Appears in:_
- [BackupStatus](#backupstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `id` _string_ |  |  |  |
| `phase` _string_ |  |  |  |
| `backupID` _string_ |  |  |  |
| `claimedAt` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ |  |  |  |


#### BackupSecretKeyReference



BackupSecretKeyReference selects one key from an Opaque Secret without exposing it.



_Appears in:_
- [BackupStatus](#backupstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ |  |  |  |
| `key` _string_ |  |  |  |


#### BackupSpec



BackupSpec configures Home Assistant's built-in backup system via WebSocket API.



_Appears in:_
- [HomeAssistantSpec](#homeassistantspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled controls whether automatic backups are configured in HA | false | Optional: \{\} <br /> |
| `recurrence` _string_ | Recurrence defines how often to create a backup | daily | Enum: [daily mon tue wed thu fri sat sun never] <br />Optional: \{\} <br /> |
| `time` _string_ | Time is the time of day to create the backup in HH:MM:SS 24-hour format (e.g. "03:00:00").<br />If empty, Home Assistant picks automatically. |  | Pattern: `^([01]\d\|2[0-3]):[0-5]\d:[0-5]\d$` <br />Optional: \{\} <br /> |
| `retentionCopies` _integer_ | RetentionCopies is the number of backup copies to keep. Nil means unlimited. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `retentionDays` _integer_ | RetentionDays is the number of days to keep backups. Nil means unlimited. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `includeDatabase` _boolean_ | IncludeDatabase controls whether the database is included in the backup. | true | Optional: \{\} <br /> |
| `agentIDs` _string array_ | AgentIDs is the list of backup agent IDs to use<br />(e.g. "backup.local", "google_drive.my_drive").<br />Defaults to ["backup.local"] if not specified. |  | Optional: \{\} <br /> |


#### BackupStatus



BackupStatus is the operator's current view of native backups.



_Appears in:_
- [HomeAssistantStatus](#homeassistantstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `observedAt` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | ObservedAt is when Home Assistant backup information was last read. |  | Optional: \{\} <br /> |
| `agents` _[BackupAgentStatus](#backupagentstatus) array_ | Agents are destinations last advertised by Home Assistant. |  | Optional: \{\} <br /> |
| `lastAttempt` _[BackupAttemptStatus](#backupattemptstatus)_ | LastAttempt is bounded evidence, not a full backup history. |  | Optional: \{\} <br /> |
| `lastSuccessfulBackupTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | LastSuccessfulBackupTime is the native archive date of the last fully<br />confirmed success, when that evidence is available. |  | Optional: \{\} <br /> |
| `request` _[BackupRequestStatus](#backuprequeststatus)_ | Request is the current durable one-shot request projection. |  | Optional: \{\} <br /> |
| `keySecretRef` _[BackupSecretKeyReference](#backupsecretkeyreference)_ | KeySecretRef identifies the protected current observed encryption key.<br />It never contains the key value. |  | Optional: \{\} <br /> |


#### BootstrapCredentials



BootstrapCredentials references a Secret containing admin credentials



_Appears in:_
- [BootstrapSpec](#bootstrapspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `secretRef` _[CredentialsSecretRef](#credentialssecretref)_ | SecretRef references a Secret containing username and password |  |  |


#### BootstrapSpec



BootstrapSpec configures automatic Home Assistant onboarding and API token creation



_Appears in:_
- [HomeAssistantSpec](#homeassistantspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled controls whether automatic bootstrap is performed | false | Optional: \{\} <br /> |
| `credentials` _[BootstrapCredentials](#bootstrapcredentials)_ | Credentials references a Secret containing username and password for the admin user<br />The Secret must have "username" and "password" keys |  |  |
| `createApiToken` _boolean_ | CreateAPIToken controls whether a long-lived access token is created after onboarding<br />The token is valid for 10 years and stored in a Secret | true | Optional: \{\} <br /> |
| `apiTokenSecretName` _string_ | APITokenSecretName is the name of the Secret where the API token will be stored<br />The Secret will have a "token" key containing the long-lived access token<br />If not specified, defaults to "\{homeassistant-name\}-homeassistant-api-token" |  | Optional: \{\} <br /> |
| `operatorAccount` _[OperatorAccountSpec](#operatoraccountspec)_ | OperatorAccount selects a separate Home Assistant identity. Omission preserves legacy behavior.<br />Legacy behavior is deprecated since v1.7.0 and scheduled for removal in v2.0.0. |  | Optional: \{\} <br /> |
| `ownerName` _string_ | OwnerName is the display name for the owner user created during onboarding | Admin | Optional: \{\} <br /> |
| `language` _string_ | Language is the language code for Home Assistant (e.g., "en", "pl") | en | Optional: \{\} <br /> |
| `location` _[LocationConfig](#locationconfig)_ | Location configures the location settings during onboarding<br />If not specified, location configuration step is skipped |  | Optional: \{\} <br /> |
| `analytics` _boolean_ | Analytics controls whether to enable analytics during onboarding<br />If not specified, analytics is disabled by default | false | Optional: \{\} <br /> |


#### BootstrapStatus



BootstrapStatus contains the status of the automatic bootstrap process



_Appears in:_
- [HomeAssistantStatus](#homeassistantstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `operatorAccount` _[OperatorAccountStatus](#operatoraccountstatus)_ | OperatorAccount contains identifiers and lifecycle observations, never credentials. |  | Optional: \{\} <br /> |
| `completed` _boolean_ | Completed indicates whether the bootstrap process has finished successfully |  | Optional: \{\} <br /> |
| `apiTokenReady` _boolean_ | APITokenReady indicates whether the API token has been created and stored |  | Optional: \{\} <br /> |
| `apiTokenSecretName` _string_ | APITokenSecretName is the name of the Secret containing the API token |  | Optional: \{\} <br /> |
| `lastAttempt` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | LastAttempt is the timestamp of the last bootstrap attempt |  | Optional: \{\} <br /> |
| `message` _string_ | Message provides additional information about the bootstrap status |  | Optional: \{\} <br /> |
| `onboardingDoneFirstSeen` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | OnboardingDoneFirstSeen is the timestamp when /api/onboarding first returned 404.<br />Used to implement confirmation delay without relying on condition LastTransitionTime<br />(which does not update when only the Reason changes). |  | Optional: \{\} <br /> |
| `loginRecoveryAttempts` _integer_ | LoginRecoveryAttempts tracks how many times login recovery was attempted.<br />Reset to zero when onboarding is confirmed fresh or bootstrap succeeds. |  | Optional: \{\} <br /> |


#### CommunityRepositoryCategory

_Underlying type:_ _string_

CommunityRepositoryCategory is a HACS repository category. Values match the
hacs.json category field exactly.

_Validation:_
- Enum: [integration plugin theme python_script template]

_Appears in:_
- [HomeAssistantCommunityRepositorySpec](#homeassistantcommunityrepositoryspec)

| Field | Description |
| --- | --- |
| `integration` |  |
| `plugin` |  |
| `theme` |  |
| `python_script` |  |
| `template` |  |


#### CommunityRepositoryPhase

_Underlying type:_ _string_

CommunityRepositoryPhase is the reconciliation lifecycle phase of a
HomeAssistantCommunityRepository.



_Appears in:_
- [HomeAssistantCommunityRepositoryStatus](#homeassistantcommunityrepositorystatus)

| Field | Description |
| --- | --- |
| `Pending` |  |
| `Validating` |  |
| `Installing` |  |
| `Installed` |  |
| `Failed` |  |
| `Removing` |  |


#### CommunityRepositorySource

_Underlying type:_ _string_

CommunityRepositorySource controls whether content comes from a source archive or release asset.

_Validation:_
- Enum: [auto archive release]

_Appears in:_
- [HomeAssistantCommunityRepositorySpec](#homeassistantcommunityrepositoryspec)

| Field | Description |
| --- | --- |
| `auto` |  |
| `archive` |  |
| `release` |  |


#### ConfigurationReloadStrategy

_Underlying type:_ _string_

ConfigurationReloadStrategy defines how configuration changes should be handled

_Validation:_
- Enum: [auto hot-reload restart]

_Appears in:_
- [HomeAssistantConfigurationSpec](#homeassistantconfigurationspec)

| Field | Description |
| --- | --- |
| `auto` | ConfigurationReloadStrategyAuto - automatically choose best strategy based on config changes<br /> |
| `hot-reload` | ConfigurationReloadStrategyHotReload - attempt to hot-reload via HA REST API<br /> |
| `restart` | ConfigurationReloadStrategyRestart - force full pod restart<br /> |


#### CredentialsSecretRef



CredentialsSecretRef references a Secret containing username and password credentials



_Appears in:_
- [BootstrapCredentials](#bootstrapcredentials)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the Secret |  |  |
| `usernameKey` _string_ | UsernameKey is the key in the Secret containing the username | username | Optional: \{\} <br /> |
| `passwordKey` _string_ | PasswordKey is the key in the Secret containing the password | password | Optional: \{\} <br /> |


#### DevicePassthroughEntry



DevicePassthroughEntry declares one host device node to expose inside the
Home Assistant container.



_Appears in:_
- [AlphaSpec](#alphaspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `hostPath` _string_ | HostPath is the device node's path on the host, e.g. /dev/ttyACM0.<br />Must be an absolute path under /dev. |  | Required: \{\} <br /> |
| `containerPath` _string_ | ContainerPath is the path the device is mounted at inside the Home<br />Assistant container. Defaults to HostPath when omitted. |  | Optional: \{\} <br /> |


#### GatewayParentRef



GatewayParentRef references an existing Gateway listener.



_Appears in:_
- [GatewaySpec](#gatewayspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the existing Gateway. |  |  |
| `namespace` _string_ | Namespace of the Gateway. When different from the HA namespace, the user<br />must provide a ReferenceGrant. |  | Optional: \{\} <br /> |
| `sectionName` _string_ | SectionName is the listener name (e.g. "https"). |  | Optional: \{\} <br /> |


#### GatewaySpec



GatewaySpec configures operator-managed Gateway API exposure for HA. Managing
Gateway API routing resources (sibling to the HA pod) is a stable opt-in — it
does not change the Home Assistant pod's networking or security context, so it
lives at the top level rather than under spec.alpha.



_Appears in:_
- [HomeAssistantSpec](#homeassistantspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled turns on operator management of Gateway API routing (HTTPRoute,<br />and optionally a Gateway). | false | Optional: \{\} <br /> |
| `host` _string_ | Host is the hostname for the route and certificate. |  | Optional: \{\} <br /> |
| `issuerRef` _[IssuerReference](#issuerreference)_ | IssuerRef references an existing cert-manager Issuer/ClusterIssuer. When<br />set (and cert-manager available), the operator issues a certificate for<br />the listener. |  | Optional: \{\} <br /> |
| `secretName` _string_ | SecretName references a bring-your-own TLS Secret for the listener.<br />Takes precedence over IssuerRef. |  | Optional: \{\} <br /> |
| `parentRef` _[GatewayParentRef](#gatewayparentref)_ | ParentRef references an existing Gateway/listener to attach the HTTPRoute<br />to. When empty and ManageGateway is true, the operator creates a Gateway. |  | Optional: \{\} <br /> |
| `manageGateway` _boolean_ | ManageGateway controls whether the operator also creates a Gateway<br />resource (not just the HTTPRoute). GatewayClass and the gateway controller<br />remain the platform's responsibility. | false | Optional: \{\} <br /> |
| `gatewayClassName` _string_ | GatewayClassName names the existing GatewayClass used by the<br />operator-created Gateway. Defaults to "traefik" when omitted. Ignored when<br />ParentRef is set. | traefik | MaxLength: 253 <br />MinLength: 1 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` <br />Optional: \{\} <br /> |
| `filters` _[HTTPRouteFilter](#httproutefilter) array_ | Filters are HTTP route-level behaviors (header modification, redirect, URL<br />rewrite) applied, in order, to the single HTTPRoute rule the operator<br />manages for this instance. Omitted/empty leaves the route unchanged from<br />its default shape. |  | Optional: \{\} <br /> |


#### HTTPConfig



HTTPConfig defines HTTP component configuration



_Appears in:_
- [HomeAssistantConfigurationSpec](#homeassistantconfigurationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `corsDomains` _string array_ | CorsDomains is a list of allowed CORS origins |  | Optional: \{\} <br /> |
| `trustProxy` _boolean_ | TrustProxy enables trust in X-Forwarded-For header |  | Optional: \{\} <br /> |
| `useXForwardedFor` _boolean_ | UseXForwardedFor enables usage of X-Forwarded-For header |  | Optional: \{\} <br /> |


#### HTTPConfigSource

_Underlying type:_ _string_

HTTPConfigSource is the channel the operator uses for the http: configuration.



_Appears in:_
- [HomeAssistantConfigurationStatus](#homeassistantconfigurationstatus)

| Field | Description |
| --- | --- |
| `Api` | HTTPConfigSourceAPI: delivered through the Home Assistant http config API.<br /> |
| `Yaml` | HTTPConfigSourceYAML: written into configuration.yaml (older Home Assistant).<br /> |


#### HTTPHeader



HTTPHeader is a single HTTP header name/value pair.



_Appears in:_
- [HTTPHeaderFilter](#httpheaderfilter)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the header. |  | MinLength: 1 <br />Pattern: `^[A-Za-z0-9!#$%&'*+\-.^_\x60\|~]+$` <br />Required: \{\} <br /> |
| `value` _string_ | Value of the header. |  | MinLength: 1 <br />Required: \{\} <br /> |


#### HTTPHeaderFilter



HTTPHeaderFilter adds, sets, or removes HTTP headers. Used for both
RequestHeaderModifier and ResponseHeaderModifier.



_Appears in:_
- [HTTPRouteFilter](#httproutefilter)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `set` _[HTTPHeader](#httpheader) array_ | Set overwrites headers already present. |  | Optional: \{\} <br /> |
| `add` _[HTTPHeader](#httpheader) array_ | Add appends headers, keeping any existing value. |  | Optional: \{\} <br /> |
| `remove` _string array_ | Remove lists header names to strip. |  | Optional: \{\} <br /> |


#### HTTPPathModifier



HTTPPathModifier describes a path replacement for HTTPRequestRedirectFilter
or HTTPURLRewriteFilter.



_Appears in:_
- [HTTPRequestRedirectFilter](#httprequestredirectfilter)
- [HTTPURLRewriteFilter](#httpurlrewritefilter)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `type` _string_ | Type selects which of the fields below applies. |  | Enum: [ReplaceFullPath ReplacePrefixMatch] <br />Required: \{\} <br /> |
| `replaceFullPath` _string_ | ReplaceFullPath is the whole replacement path. Must be set, and only be<br />set, when Type is ReplaceFullPath. |  | Optional: \{\} <br /> |
| `replacePrefixMatch` _string_ | ReplacePrefixMatch is the replacement for the matched path prefix. Must<br />be set, and only be set, when Type is ReplacePrefixMatch. |  | Optional: \{\} <br /> |


#### HTTPRequestRedirectFilter



HTTPRequestRedirectFilter redirects the request to a different
scheme/hostname/path/port, optionally with a specific status code.



_Appears in:_
- [HTTPRouteFilter](#httproutefilter)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `scheme` _string_ | Scheme replaces the request scheme (e.g. "https"). |  | Optional: \{\} <br /> |
| `hostname` _string_ | Hostname replaces the request hostname. |  | Optional: \{\} <br /> |
| `path` _[HTTPPathModifier](#httppathmodifier)_ | Path replaces the request path. |  | Optional: \{\} <br /> |
| `port` _integer_ | Port replaces the request port. |  | Optional: \{\} <br /> |
| `statusCode` _integer_ | StatusCode is the redirect status code. |  | Enum: [301 302 303 307 308] <br />Optional: \{\} <br /> |


#### HTTPRouteFilter



HTTPRouteFilter is one user-declared route behavior attached to the HTTP
route exposing a HomeAssistant instance through Gateway API. Mirrors the
field names/shape of upstream Gateway API's own HTTPRouteFilter, limited to
the four supported types: RequestHeaderModifier, ResponseHeaderModifier,
RequestRedirect, URLRewrite. Exactly the sub-object matching Type must be
set; the webhook rejects any other combination.



_Appears in:_
- [GatewaySpec](#gatewayspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `type` _string_ | Type selects which of the sub-objects below applies. |  | Enum: [RequestHeaderModifier ResponseHeaderModifier RequestRedirect URLRewrite] <br />Required: \{\} <br /> |
| `requestHeaderModifier` _[HTTPHeaderFilter](#httpheaderfilter)_ | RequestHeaderModifier modifies request headers. Must be set, and only be<br />set, when Type is RequestHeaderModifier. |  | Optional: \{\} <br /> |
| `responseHeaderModifier` _[HTTPHeaderFilter](#httpheaderfilter)_ | ResponseHeaderModifier modifies response headers. Must be set, and only<br />be set, when Type is ResponseHeaderModifier. |  | Optional: \{\} <br /> |
| `requestRedirect` _[HTTPRequestRedirectFilter](#httprequestredirectfilter)_ | RequestRedirect redirects the request. Must be set, and only be set,<br />when Type is RequestRedirect. |  | Optional: \{\} <br /> |
| `urlRewrite` _[HTTPURLRewriteFilter](#httpurlrewritefilter)_ | URLRewrite rewrites the request path/hostname. Must be set, and only be<br />set, when Type is URLRewrite. |  | Optional: \{\} <br /> |


#### HTTPURLRewriteFilter



HTTPURLRewriteFilter rewrites the request hostname/path before it reaches
Home Assistant.



_Appears in:_
- [HTTPRouteFilter](#httproutefilter)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `hostname` _string_ | Hostname replaces the request hostname. |  | Optional: \{\} <br /> |
| `path` _[HTTPPathModifier](#httppathmodifier)_ | Path replaces the request path. |  | Optional: \{\} <br /> |


#### HomeAssistant



HomeAssistant is the Schema for the homeassistants API.



_Appears in:_
- [HomeAssistantList](#homeassistantlist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistant` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[HomeAssistantSpec](#homeassistantspec)_ |  |  |  |
| `status` _[HomeAssistantStatus](#homeassistantstatus)_ |  |  |  |


#### HomeAssistantArea



HomeAssistantArea is the Schema for the homeassistantareas API



_Appears in:_
- [HomeAssistantAreaList](#homeassistantarealist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantArea` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  | Optional: \{\} <br /> |
| `spec` _[HomeAssistantAreaSpec](#homeassistantareaspec)_ |  |  | Required: \{\} <br /> |
| `status` _[HomeAssistantAreaStatus](#homeassistantareastatus)_ |  |  | Optional: \{\} <br /> |


#### HomeAssistantAreaList



HomeAssistantAreaList contains a list of HomeAssistantArea





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantAreaList` | | |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[HomeAssistantArea](#homeassistantarea) array_ |  |  |  |


#### HomeAssistantAreaSpec



HomeAssistantAreaSpec defines the desired state of HomeAssistantArea



_Appears in:_
- [HomeAssistantArea](#homeassistantarea)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `homeAssistantRef` _[HomeAssistantReference](#homeassistantreference)_ | homeAssistantRef is a reference to the HomeAssistant CR this area belongs to |  | Required: \{\} <br /> |
| `name` _string_ | name is the display name of the area in Home Assistant |  | MinLength: 1 <br />Required: \{\} <br /> |
| `floorName` _string_ | floorName is the name of the HomeAssistantFloor CR to assign this area to (resolved at reconcile time) |  | Optional: \{\} <br /> |
| `icon` _string_ | icon is the Material Design Icon for the area (e.g. "mdi:sofa") |  | Optional: \{\} <br /> |
| `labels` _string array_ | labels is a list of HomeAssistantLabel CR names to assign to this area (resolved at reconcile time) |  | Optional: \{\} <br /> |


#### HomeAssistantAreaStatus



HomeAssistantAreaStatus defines the observed state of HomeAssistantArea



_Appears in:_
- [HomeAssistantArea](#homeassistantarea)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `areaID` _string_ | areaID is the ID assigned by Home Assistant after creation |  | Optional: \{\} <br /> |
| `observedGeneration` _integer_ | observedGeneration is the most recent generation observed |  | Optional: \{\} <br /> |
| `lastError` _string_ | lastError contains the error message from the last failed operation<br />Cleared when operation succeeds |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | conditions represent the current state of the HomeAssistantArea resource |  | Optional: \{\} <br /> |


#### HomeAssistantAutomation



HomeAssistantAutomation is the Schema for the homeassistantautomations API



_Appears in:_
- [HomeAssistantAutomationList](#homeassistantautomationlist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantAutomation` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[HomeAssistantAutomationSpec](#homeassistantautomationspec)_ |  |  |  |
| `status` _[HomeAssistantAutomationStatus](#homeassistantautomationstatus)_ |  |  |  |


#### HomeAssistantAutomationList



HomeAssistantAutomationList contains a list of HomeAssistantAutomation





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantAutomationList` | | |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[HomeAssistantAutomation](#homeassistantautomation) array_ |  |  |  |


#### HomeAssistantAutomationSpec



HomeAssistantAutomationSpec defines the desired state of HomeAssistantAutomation



_Appears in:_
- [HomeAssistantAutomation](#homeassistantautomation)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `homeAssistantRef` _[HomeAssistantReference](#homeassistantreference)_ | HomeAssistantRef references the HomeAssistant CR that will use this automation |  | Required: \{\} <br /> |
| `id` _string_ | ID is a unique identifier for the automation (used by Home Assistant)<br />If not specified, will be auto-generated from the CR name<br />Must contain only lowercase letters, digits, and underscores. Existing<br />resources with an id predating this constraint (uppercase letters or<br />hyphens) keep working until their next update, which will then be<br />rejected until id is renamed to a conforming value. |  | Pattern: `^[a-z][a-z0-9_]*$` <br />Optional: \{\} <br /> |
| `alias` _string_ | Alias is a user-friendly name for the automation |  | MinLength: 1 <br />Required: \{\} <br /> |
| `description` _string_ | Description provides details about what the automation does |  | Optional: \{\} <br /> |
| `triggers` _[AutomationTrigger](#automationtrigger) array_ | Triggers define the events that will trigger this automation<br />At least one trigger is required |  | MinItems: 1 <br />Required: \{\} <br /> |
| `conditions` _[AutomationCondition](#automationcondition) array_ | Conditions define requirements that must be met for the automation to execute<br />All conditions must evaluate to true for the automation to run |  | Optional: \{\} <br /> |
| `actions` _[AutomationAction](#automationaction) array_ | Actions define the sequence of tasks to execute when triggered<br />At least one action is required |  | MinItems: 1 <br />Required: \{\} <br /> |
| `mode` _[AutomationMode](#automationmode)_ | Mode defines how the automation should behave when triggered again while already running | single | Enum: [single restart queued parallel] <br />Optional: \{\} <br /> |
| `max` _integer_ | Max defines the maximum number of concurrent or queued runs (for queued/parallel modes) | 10 | Minimum: 1 <br />Optional: \{\} <br /> |
| `maxExceeded` _string_ | MaxExceeded defines the log severity level when max is exceeded (silent, info, warning, error) | warning | Enum: [silent info warning error] <br />Optional: \{\} <br /> |
| `initialState` _boolean_ | InitialState defines whether the automation should be enabled at startup<br />If not specified, the last state is restored |  | Optional: \{\} <br /> |
| `autoReload` _boolean_ | AutoReload enables automatic hot-reload when automation changes<br />If false, requires manual reload or pod restart | true | Optional: \{\} <br /> |
| `enabled` _boolean_ | Enabled controls whether this automation is active<br />Can be used to temporarily disable without deleting the CR | true | Optional: \{\} <br /> |


#### HomeAssistantAutomationStatus



HomeAssistantAutomationStatus defines the observed state of HomeAssistantAutomation



_Appears in:_
- [HomeAssistantAutomation](#homeassistantautomation)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | Conditions represent the latest available observations of the HomeAssistantAutomation state |  | Optional: \{\} <br /> |
| `automationHash` _string_ | AutomationHash is the SHA256 hash of the current automation configuration<br />Used to detect changes and determine if reload is needed |  | Optional: \{\} <br /> |
| `lastReloadTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | LastReloadTime is the timestamp of the last successful reload |  | Optional: \{\} <br /> |
| `lastTriggeredTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | LastTriggeredTime is the timestamp when the automation was last triggered (if available from HA) |  | Optional: \{\} <br /> |
| `lastError` _string_ | LastError contains the error message from the last failed operation<br />Cleared when operation succeeds |  | Optional: \{\} <br /> |
| `lastReloadMethod` _string_ | LastReloadMethod indicates how the last reload was performed<br />Possible values: "hot-reload", "restart", "none" |  | Optional: \{\} <br /> |
| `observedGeneration` _integer_ | ObservedGeneration reflects the generation of the most recently observed HomeAssistantAutomation |  | Optional: \{\} <br /> |


#### HomeAssistantCommunityRepository



HomeAssistantCommunityRepository installs a HACS-compatible community extension
into an existing HomeAssistant instance without requiring HACS or its UI.



_Appears in:_
- [HomeAssistantCommunityRepositoryList](#homeassistantcommunityrepositorylist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantCommunityRepository` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[HomeAssistantCommunityRepositorySpec](#homeassistantcommunityrepositoryspec)_ |  |  |  |
| `status` _[HomeAssistantCommunityRepositoryStatus](#homeassistantcommunityrepositorystatus)_ |  |  |  |


#### HomeAssistantCommunityRepositoryList



HomeAssistantCommunityRepositoryList contains a list of community repositories.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantCommunityRepositoryList` | | |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[HomeAssistantCommunityRepository](#homeassistantcommunityrepository) array_ |  |  |  |


#### HomeAssistantCommunityRepositorySpec



HomeAssistantCommunityRepositorySpec defines the desired state of a
HomeAssistantCommunityRepository.



_Appears in:_
- [HomeAssistantCommunityRepository](#homeassistantcommunityrepository)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `homeAssistantRef` _[HomeAssistantReference](#homeassistantreference)_ | HomeAssistantRef references the HomeAssistant instance to install this repository into. |  | Required: \{\} <br /> |
| `category` _[CommunityRepositoryCategory](#communityrepositorycategory)_ | Category is the HACS repository category. appdaemon and netdaemon require a<br />separate runtime this operator does not deploy. |  | Enum: [integration plugin theme python_script template] <br />Required: \{\} <br /> |
| `repository` _string_ | Repository is the GitHub "owner/repo" shorthand, not a full URL. |  | Pattern: `^[\w.-]+/[\w.-]+$` <br />Required: \{\} <br /> |
| `ref` _string_ | Ref is the explicit tag, branch, or commit SHA to install. |  | MinLength: 1 <br />Pattern: `^[\w][\w.\-/]*$` <br />Required: \{\} <br /> |
| `source` _[CommunityRepositorySource](#communityrepositorysource)_ | Source selects the installation source. auto prefers matching plugin release<br />assets unless hacs.json sets content_in_root, then falls back to the archive.<br />archive uses only the source archive. release requires a matching exact-tag<br />JavaScript asset and is supported only for plugins. | auto | Enum: [auto archive release] <br />Optional: \{\} <br /> |


#### HomeAssistantCommunityRepositoryStatus



HomeAssistantCommunityRepositoryStatus defines the observed state of a
HomeAssistantCommunityRepository.



_Appears in:_
- [HomeAssistantCommunityRepository](#homeassistantcommunityrepository)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `phase` _[CommunityRepositoryPhase](#communityrepositoryphase)_ | Phase is the current lifecycle phase. |  | Optional: \{\} <br /> |
| `installedVersion` _string_ | InstalledVersion is the last ref that was successfully validated and activated. |  | Optional: \{\} <br /> |
| `resolvedTarget` _string_ | ResolvedTarget is the install target used for conflict detection. |  | Optional: \{\} <br /> |
| `lastError` _string_ | LastError contains a human-readable error message from the last failed operation. |  | Optional: \{\} <br /> |
| `installingSince` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | InstallingSince records when the resource most recently entered Installing. |  | Optional: \{\} <br /> |
| `nextRetryTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | NextRetryTime is the earliest retry after a transient repository fetch or release lookup failure.<br />It includes the default retry delay and any longer delay requested by GitHub.<br />A spec change bypasses this delay. |  | Optional: \{\} <br /> |
| `observedGeneration` _integer_ | ObservedGeneration reflects the generation most recently observed by the controller. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | Conditions represent the latest available observations of repository state. |  | Optional: \{\} <br /> |


#### HomeAssistantConfiguration



HomeAssistantConfiguration is the Schema for the homeassistantconfigurations API.



_Appears in:_
- [HomeAssistantConfigurationList](#homeassistantconfigurationlist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantConfiguration` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[HomeAssistantConfigurationSpec](#homeassistantconfigurationspec)_ |  |  |  |
| `status` _[HomeAssistantConfigurationStatus](#homeassistantconfigurationstatus)_ |  |  |  |


#### HomeAssistantConfigurationList



HomeAssistantConfigurationList contains a list of HomeAssistantConfiguration.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantConfigurationList` | | |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[HomeAssistantConfiguration](#homeassistantconfiguration) array_ |  |  |  |


#### HomeAssistantConfigurationSpec



HomeAssistantConfigurationSpec defines the desired state of HomeAssistantConfiguration



_Appears in:_
- [HomeAssistantConfiguration](#homeassistantconfiguration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `homeAssistantRef` _[HomeAssistantReference](#homeassistantreference)_ | HomeAssistantRef references the HomeAssistant CR that will use this configuration |  | Required: \{\} <br /> |
| `configuration` _string_ | Configuration contains the full configuration.yaml content as a string<br />This is the raw YAML configuration for Home Assistant |  | Required: \{\} <br /> |
| `reloadStrategy` _[ConfigurationReloadStrategy](#configurationreloadstrategy)_ | ReloadStrategy defines how configuration changes should be applied | auto | Enum: [auto hot-reload restart] <br />Optional: \{\} <br /> |
| `autoReload` _boolean_ | AutoReload enables automatic reloading/restart when configuration changes | true | Optional: \{\} <br /> |
| `http` _[HTTPConfig](#httpconfig)_ | HTTP component configuration (optional typed section) |  | Optional: \{\} <br /> |
| `logger` _[LoggerConfig](#loggerconfig)_ | Logger component configuration (optional typed section) |  | Optional: \{\} <br /> |
| `recorder` _[RecorderConfig](#recorderconfig)_ | Recorder component configuration (optional typed section) |  | Optional: \{\} <br /> |
| `mqtt` _[MQTTConfig](#mqttconfig)_ | MQTT component configuration (optional typed section) |  | Optional: \{\} <br /> |
| `pruneOrphanedHelpers` _boolean_ | PruneOrphanedHelpers enables best-effort removal of Home Assistant entity<br />registry entries for helpers that were defined in this configuration and<br />have since been removed. Only YAML-defined helpers in the input_* domains<br />plus timer, counter and template are eligible; entities provided by<br />integrations (for example MQTT, SUPLA or Shelly) are never touched.<br />Disabled by default: without this opt-in, removed helpers stay in the<br />registry as unavailable entities. |  | Optional: \{\} <br /> |


#### HomeAssistantConfigurationStatus



HomeAssistantConfigurationStatus defines the observed state of HomeAssistantConfiguration



_Appears in:_
- [HomeAssistantConfiguration](#homeassistantconfiguration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | Conditions represent the latest available observations of the HomeAssistantConfiguration state |  | Optional: \{\} <br /> |
| `configHash` _string_ | ConfigHash is the SHA256 hash of the current configuration<br />Used to detect changes and determine if reload is needed |  | Optional: \{\} <br /> |
| `lastReloadTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | LastReloadTime is the timestamp of the last successful reload/restart |  | Optional: \{\} <br /> |
| `lastReloadMethod` _string_ | LastReloadMethod indicates how the last reload was performed (hot-reload or restart) |  | Optional: \{\} <br /> |
| `lastError` _string_ | LastError contains the error message from the last failed reload attempt<br />Cleared when reload succeeds |  | Optional: \{\} <br /> |
| `observedGeneration` _integer_ | Generation tracks the generation of the spec that the status reflects |  | Optional: \{\} <br /> |
| `trustedProxiesDefaulted` _boolean_ | TrustedProxiesDefaulted reports whether the operator's default<br />http.trusted_proxies / http.use_x_forwarded_for values are currently<br />active in the generated configuration for the referenced HomeAssistant.<br />false covers every case where they are not active (not exposed via<br />Ingress/Gateway, opted out via spec.disableDefaultTrustedProxies, or the<br />user already manages these keys themselves) — see the HomeAssistant's own<br />ExposureReady condition message for which of those it is. |  | Optional: \{\} <br /> |
| `httpConfigSource` _[HTTPConfigSource](#httpconfigsource)_ | HTTPConfigSource reports which channel the operator uses to deliver the<br />http: configuration to the referenced HomeAssistant: "Api" on Home<br />Assistant 2026.8+ (the http config WebSocket API), "Yaml" on older<br />versions (the http: block in configuration.yaml). Empty until the operator<br />has been able to determine it (the instance not yet reachable). |  | Enum: [Api Yaml] <br />Optional: \{\} <br /> |


#### HomeAssistantFloor



HomeAssistantFloor is the Schema for the homeassistantfloors API



_Appears in:_
- [HomeAssistantFloorList](#homeassistantfloorlist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantFloor` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  | Optional: \{\} <br /> |
| `spec` _[HomeAssistantFloorSpec](#homeassistantfloorspec)_ |  |  | Required: \{\} <br /> |
| `status` _[HomeAssistantFloorStatus](#homeassistantfloorstatus)_ |  |  | Optional: \{\} <br /> |


#### HomeAssistantFloorList



HomeAssistantFloorList contains a list of HomeAssistantFloor





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantFloorList` | | |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[HomeAssistantFloor](#homeassistantfloor) array_ |  |  |  |


#### HomeAssistantFloorSpec



HomeAssistantFloorSpec defines the desired state of HomeAssistantFloor



_Appears in:_
- [HomeAssistantFloor](#homeassistantfloor)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `homeAssistantRef` _[HomeAssistantReference](#homeassistantreference)_ | homeAssistantRef is a reference to the HomeAssistant CR this floor belongs to |  | Required: \{\} <br /> |
| `name` _string_ | name is the display name of the floor in Home Assistant |  | MinLength: 1 <br />Required: \{\} <br /> |
| `level` _integer_ | level is the floor level (e.g. 0 for ground, 1 for first, -1 for basement) |  | Optional: \{\} <br /> |
| `icon` _string_ | icon is the Material Design Icon for the floor (e.g. "mdi:home-floor-1") |  | Optional: \{\} <br /> |


#### HomeAssistantFloorStatus



HomeAssistantFloorStatus defines the observed state of HomeAssistantFloor



_Appears in:_
- [HomeAssistantFloor](#homeassistantfloor)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `floorID` _string_ | floorID is the ID assigned by Home Assistant after creation |  | Optional: \{\} <br /> |
| `observedGeneration` _integer_ | observedGeneration is the most recent generation observed |  | Optional: \{\} <br /> |
| `lastError` _string_ | lastError contains the error message from the last failed operation<br />Cleared when operation succeeds |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | conditions represent the current state of the HomeAssistantFloor resource |  | Optional: \{\} <br /> |


#### HomeAssistantIntegration



HomeAssistantIntegration manages a Home Assistant integration (config entry) via the Config Flow API.
It supports create, adopt, reconfigure (in place where possible, otherwise delete+re-create on
spec change), and cleanup via finalizer.
Multi-step Config Flows are answered through spec.steps; the Generic Camera
user_confirm step is confirmed automatically. Flows that need physical device
interaction are not supported (e.g. ZHA, Zigbee2MQTT).



_Appears in:_
- [HomeAssistantIntegrationList](#homeassistantintegrationlist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantIntegration` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[HomeAssistantIntegrationSpec](#homeassistantintegrationspec)_ |  |  |  |
| `status` _[HomeAssistantIntegrationStatus](#homeassistantintegrationstatus)_ |  |  |  |


#### HomeAssistantIntegrationList



HomeAssistantIntegrationList contains a list of HomeAssistantIntegration





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantIntegrationList` | | |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[HomeAssistantIntegration](#homeassistantintegration) array_ |  |  |  |


#### HomeAssistantIntegrationSpec



HomeAssistantIntegrationSpec defines the desired state of HomeAssistantIntegration



_Appears in:_
- [HomeAssistantIntegration](#homeassistantintegration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `homeAssistantRef` _[HomeAssistantReference](#homeassistantreference)_ | HomeAssistantRef references the HomeAssistant instance to configure |  | Required: \{\} <br /> |
| `domain` _string_ | Domain is the integration name in Home Assistant (e.g. "mqtt", "esphome", "recorder") |  | MinLength: 1 <br />Required: \{\} <br /> |
| `configuration` _object (keys:string, values:[IntegrationValue](#integrationvalue))_ | Configuration contains fields submitted to the initial Config Flow form, whatever its step_id.<br />Keys are field names from the data_schema; values are plain text or Secret references.<br />It cannot be combined with a steps entry for the same step. |  | Optional: \{\} <br /> |
| `steps` _[IntegrationFlowStep](#integrationflowstep) array_ | Steps answers Config Flow steps by their step_id: a menu with menuOption, a<br />form with configuration. The first step can be answered here or by<br />spec.configuration, not by both. Each entry is submitted at most once per flow.<br />With steps set, the operator only replaces or deletes a config entry it created<br />itself, and does not retry a flow whose outcome is unknown. |  | MaxItems: 10 <br />Optional: \{\} <br /> |


#### HomeAssistantIntegrationStatus



HomeAssistantIntegrationStatus defines the observed state of HomeAssistantIntegration



_Appears in:_
- [HomeAssistantIntegration](#homeassistantintegration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `entryID` _string_ | EntryID is the Home Assistant config entry ID created or adopted by the Config Flow |  | Optional: \{\} <br /> |
| `entryOrigin` _[IntegrationEntryOrigin](#integrationentryorigin)_ | EntryOrigin records whether the operator created the config entry or adopted an<br />existing one. Empty means unknown (recorded by an older operator version) and is<br />treated as Adopted. |  | Enum: [Created Adopted] <br />Optional: \{\} <br /> |
| `flowAttempt` _[IntegrationFlowAttempt](#integrationflowattempt)_ | FlowAttempt describes the last unfinished flow: one that creates a config entry, for<br />a resource with spec.steps, or one that changes the config entry in place, for every<br />resource. It is cleared once the config entry has the configuration of the spec. |  | Optional: \{\} <br /> |
| `configHash` _string_ | ConfigHash is the SHA256 hash of the resolved configuration values.<br />Used to detect spec changes and trigger reconfiguration (in place if Home Assistant<br />supports it for the changed fields, otherwise delete + re-create). |  | Optional: \{\} <br /> |
| `appliedConfiguration` _[IntegrationAppliedConfiguration](#integrationappliedconfiguration)_ | AppliedConfiguration records the applied fields, to tell which ones a change affects. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | Conditions represent the latest available observations of the integration state |  | Optional: \{\} <br /> |
| `lastError` _string_ | LastError contains the error message from the last failed operation<br />Cleared when operation succeeds |  | Optional: \{\} <br /> |
| `observedGeneration` _integer_ | ObservedGeneration reflects the generation of the most recently observed CR |  | Optional: \{\} <br /> |


#### HomeAssistantLabel



HomeAssistantLabel is the Schema for the homeassistantlabels API



_Appears in:_
- [HomeAssistantLabelList](#homeassistantlabellist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantLabel` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  | Optional: \{\} <br /> |
| `spec` _[HomeAssistantLabelSpec](#homeassistantlabelspec)_ |  |  | Required: \{\} <br /> |
| `status` _[HomeAssistantLabelStatus](#homeassistantlabelstatus)_ |  |  | Optional: \{\} <br /> |


#### HomeAssistantLabelList



HomeAssistantLabelList contains a list of HomeAssistantLabel





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantLabelList` | | |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[HomeAssistantLabel](#homeassistantlabel) array_ |  |  |  |


#### HomeAssistantLabelSpec



HomeAssistantLabelSpec defines the desired state of HomeAssistantLabel



_Appears in:_
- [HomeAssistantLabel](#homeassistantlabel)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `homeAssistantRef` _[HomeAssistantReference](#homeassistantreference)_ | homeAssistantRef is a reference to the HomeAssistant CR this label belongs to |  | Required: \{\} <br /> |
| `name` _string_ | name is the display name of the label in Home Assistant |  | MinLength: 1 <br />Required: \{\} <br /> |
| `icon` _string_ | icon is the Material Design Icon for the label (e.g. "mdi:tag") |  | Optional: \{\} <br /> |
| `color` _string_ | color is the label color (e.g. "red", "blue", "green") |  | Optional: \{\} <br /> |


#### HomeAssistantLabelStatus



HomeAssistantLabelStatus defines the observed state of HomeAssistantLabel



_Appears in:_
- [HomeAssistantLabel](#homeassistantlabel)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `labelID` _string_ | labelID is the ID assigned by Home Assistant after creation |  | Optional: \{\} <br /> |
| `observedGeneration` _integer_ | observedGeneration is the most recent generation observed |  | Optional: \{\} <br /> |
| `lastError` _string_ | lastError contains the error message from the last failed operation<br />Cleared when operation succeeds |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | conditions represent the current state of the HomeAssistantLabel resource |  | Optional: \{\} <br /> |


#### HomeAssistantList



HomeAssistantList contains a list of HomeAssistant.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantList` | | |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[HomeAssistant](#homeassistant) array_ |  |  |  |


#### HomeAssistantPhase

_Underlying type:_ _string_

HomeAssistantPhase represents the current phase of the HomeAssistant instance.

_Validation:_
- Enum: [Pending Running Failed Unknown]

_Appears in:_
- [HomeAssistantStatus](#homeassistantstatus)

| Field | Description |
| --- | --- |
| `Pending` |  |
| `Running` |  |
| `Failed` |  |
| `Unknown` |  |


#### HomeAssistantReference



HomeAssistantReference references a HomeAssistant CR.



_Appears in:_
- [HomeAssistantAreaSpec](#homeassistantareaspec)
- [HomeAssistantAutomationSpec](#homeassistantautomationspec)
- [HomeAssistantCommunityRepositorySpec](#homeassistantcommunityrepositoryspec)
- [HomeAssistantConfigurationSpec](#homeassistantconfigurationspec)
- [HomeAssistantFloorSpec](#homeassistantfloorspec)
- [HomeAssistantIntegrationSpec](#homeassistantintegrationspec)
- [HomeAssistantLabelSpec](#homeassistantlabelspec)
- [HomeAssistantSceneSpec](#homeassistantscenespec)
- [HomeAssistantScriptSpec](#homeassistantscriptspec)
- [HomeAssistantSecretsSpec](#homeassistantsecretsspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the HomeAssistant resource |  | MinLength: 1 <br />Required: \{\} <br /> |


#### HomeAssistantScene



HomeAssistantScene is the Schema for the homeassistantscenes API



_Appears in:_
- [HomeAssistantSceneList](#homeassistantscenelist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantScene` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[HomeAssistantSceneSpec](#homeassistantscenespec)_ |  |  |  |
| `status` _[HomeAssistantSceneStatus](#homeassistantscenestatus)_ |  |  |  |


#### HomeAssistantSceneList



HomeAssistantSceneList contains a list of HomeAssistantScene





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantSceneList` | | |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[HomeAssistantScene](#homeassistantscene) array_ |  |  |  |


#### HomeAssistantSceneSpec



HomeAssistantSceneSpec defines the desired state of HomeAssistantScene



_Appears in:_
- [HomeAssistantScene](#homeassistantscene)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `homeAssistantRef` _[HomeAssistantReference](#homeassistantreference)_ | HomeAssistantRef references the HomeAssistant CR that will use this scene |  | Required: \{\} <br /> |
| `id` _string_ | ID is a unique identifier for the scene (used by Home Assistant)<br />If not specified, will be auto-generated from the CR name<br />Must contain only lowercase letters, digits, and underscores. Existing<br />resources with an id predating this constraint (uppercase letters or<br />hyphens) keep working until their next update, which will then be<br />rejected until id is renamed to a conforming value. |  | Pattern: `^[a-z][a-z0-9_]*$` <br />Optional: \{\} <br /> |
| `name` _string_ | Name is a user-friendly name for the scene (displayed in Home Assistant UI)<br />If not specified, the CR name will be used |  | MinLength: 1 <br />Optional: \{\} <br /> |
| `icon` _string_ | Icon is a Material Design icon for the scene (e.g., "mdi:movie", "mdi:candle")<br />See https://mdi.bessarabov.com/ for available icons |  | Optional: \{\} <br /> |
| `entities` _[SceneEntity](#sceneentity) array_ | Entities define the list of devices and their states to set when scene is activated<br />At least one entity is required |  | MinItems: 1 <br />Required: \{\} <br /> |
| `autoReload` _boolean_ | AutoReload enables automatic hot-reload when scene configuration changes<br />If false, requires manual reload or pod restart | true | Optional: \{\} <br /> |


#### HomeAssistantSceneStatus



HomeAssistantSceneStatus defines the observed state of HomeAssistantScene



_Appears in:_
- [HomeAssistantScene](#homeassistantscene)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | Conditions represent the latest available observations of the HomeAssistantScene state |  | Optional: \{\} <br /> |
| `sceneHash` _string_ | SceneHash is the SHA256 hash of the current scene configuration<br />Used to detect changes and determine if reload is needed |  | Optional: \{\} <br /> |
| `lastReloadTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | LastReloadTime is the timestamp of the last successful reload |  | Optional: \{\} <br /> |
| `lastActivated` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | LastActivated is the timestamp when the scene was last activated (if available from HA) |  | Optional: \{\} <br /> |
| `lastError` _string_ | LastError contains the error message from the last failed operation<br />Cleared when operation succeeds |  | Optional: \{\} <br /> |
| `entityCount` _integer_ | EntityCount is the number of entities defined in the scene<br />Updated by the controller for display in kubectl output |  | Optional: \{\} <br /> |
| `observedGeneration` _integer_ | ObservedGeneration reflects the generation of the most recently observed HomeAssistantScene |  | Optional: \{\} <br /> |


#### HomeAssistantScript



HomeAssistantScript is the Schema for the homeassistantscripts API



_Appears in:_
- [HomeAssistantScriptList](#homeassistantscriptlist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantScript` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[HomeAssistantScriptSpec](#homeassistantscriptspec)_ |  |  |  |
| `status` _[HomeAssistantScriptStatus](#homeassistantscriptstatus)_ |  |  |  |


#### HomeAssistantScriptList



HomeAssistantScriptList contains a list of HomeAssistantScript





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantScriptList` | | |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[HomeAssistantScript](#homeassistantscript) array_ |  |  |  |


#### HomeAssistantScriptSpec



HomeAssistantScriptSpec defines the desired state of HomeAssistantScript



_Appears in:_
- [HomeAssistantScript](#homeassistantscript)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `homeAssistantRef` _[HomeAssistantReference](#homeassistantreference)_ | HomeAssistantRef references the HomeAssistant CR that will use this script |  | Required: \{\} <br /> |
| `id` _string_ | ID is a unique identifier for the script (used by Home Assistant)<br />If not specified, will be auto-generated from the CR name<br />Must contain only lowercase letters, digits, and underscores |  | Pattern: `^[a-z][a-z0-9_]*$` <br />Optional: \{\} <br /> |
| `alias` _string_ | Alias is a user-friendly name for the script |  | MinLength: 1 <br />Required: \{\} <br /> |
| `description` _string_ | Description provides details about what the script does |  | Optional: \{\} <br /> |
| `icon` _string_ | Icon is a Material Design icon for the script (e.g., "mdi:script", "mdi:play")<br />See https://mdi.bessarabov.com/ for available icons |  | Optional: \{\} <br /> |
| `sequence` _[ScriptAction](#scriptaction) array_ | Sequence defines the list of actions to execute when the script is called<br />At least one action is required |  | MinItems: 1 <br />Required: \{\} <br /> |
| `fields` _object (keys:string, values:[ScriptField](#scriptfield))_ | Fields define input parameters for the script<br />These allow the script to accept arguments when called |  | Optional: \{\} <br /> |
| `mode` _[ScriptMode](#scriptmode)_ | Mode defines how the script should behave when called again while already running | single | Enum: [single restart queued parallel] <br />Optional: \{\} <br /> |
| `max` _integer_ | Max defines the maximum number of concurrent or queued runs (for queued/parallel modes) | 10 | Minimum: 1 <br />Optional: \{\} <br /> |
| `maxExceeded` _string_ | MaxExceeded defines the log severity level when max is exceeded (silent, info, warning, error) | warning | Enum: [silent info warning error] <br />Optional: \{\} <br /> |
| `autoReload` _boolean_ | AutoReload enables automatic hot-reload when script changes<br />If false, requires manual reload or pod restart | true | Optional: \{\} <br /> |


#### HomeAssistantScriptStatus



HomeAssistantScriptStatus defines the observed state of HomeAssistantScript



_Appears in:_
- [HomeAssistantScript](#homeassistantscript)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | Conditions represent the latest available observations of the HomeAssistantScript state |  | Optional: \{\} <br /> |
| `scriptHash` _string_ | ScriptHash is the SHA256 hash of the current script configuration<br />Used to detect changes and determine if reload is needed |  | Optional: \{\} <br /> |
| `lastReloadTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | LastReloadTime is the timestamp of the last successful reload |  | Optional: \{\} <br /> |
| `lastRunTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | LastRunTime is the timestamp when the script was last executed (if available from HA) |  | Optional: \{\} <br /> |
| `lastError` _string_ | LastError contains the error message from the last failed operation<br />Cleared when operation succeeds |  | Optional: \{\} <br /> |
| `lastReloadMethod` _string_ | LastReloadMethod indicates how the last reload was performed<br />Possible values: "hot-reload" (success), "failed" (all retries exhausted), "none" (skipped/initial) |  | Optional: \{\} <br /> |
| `observedGeneration` _integer_ | ObservedGeneration reflects the generation of the most recently observed HomeAssistantScript |  | Optional: \{\} <br /> |


#### HomeAssistantSecrets



HomeAssistantSecrets is the Schema for the homeassistantsecrets API.



_Appears in:_
- [HomeAssistantSecretsList](#homeassistantsecretslist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantSecrets` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[HomeAssistantSecretsSpec](#homeassistantsecretsspec)_ |  |  |  |
| `status` _[HomeAssistantSecretsStatus](#homeassistantsecretsstatus)_ |  |  |  |


#### HomeAssistantSecretsList



HomeAssistantSecretsList contains a list of HomeAssistantSecrets.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1` | | |
| `kind` _string_ | `HomeAssistantSecretsList` | | |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[HomeAssistantSecrets](#homeassistantsecrets) array_ |  |  |  |


#### HomeAssistantSecretsSpec



HomeAssistantSecretsSpec defines the desired state of HomeAssistantSecrets.



_Appears in:_
- [HomeAssistantSecrets](#homeassistantsecrets)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `homeAssistantRef` _[HomeAssistantReference](#homeassistantreference)_ | HomeAssistantRef references the HomeAssistant CR that will use these secrets |  | Required: \{\} <br /> |
| `secretRefs` _[SecretKeyReference](#secretkeyreference) array_ | SecretRefs is a list of references to Kubernetes Secrets.<br />Keys from these Secrets will be merged into the generated secrets.yaml |  | MinItems: 1 <br />Required: \{\} <br /> |
| `autoRestart` _boolean_ | AutoRestart controls whether the Home Assistant pod should be automatically<br />restarted when secrets change. When enabled, the controller updates an annotation<br />on the StatefulSet to trigger a rolling restart. | true | Optional: \{\} <br /> |


#### HomeAssistantSecretsStatus



HomeAssistantSecretsStatus defines the observed state of HomeAssistantSecrets.



_Appears in:_
- [HomeAssistantSecrets](#homeassistantsecrets)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | Conditions represent the latest available observations of the HomeAssistantSecrets state |  | Optional: \{\} <br /> |
| `secretsHash` _string_ | SecretsHash is the SHA256 hash of the generated secrets.yaml content.<br />Used to detect changes and trigger pod restarts. |  | Optional: \{\} <br /> |
| `lastUpdated` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | LastUpdated is the timestamp when the secrets were last updated |  | Optional: \{\} <br /> |
| `observedGeneration` _integer_ | ObservedGeneration reflects the generation of the most recently observed HomeAssistantSecrets |  | Optional: \{\} <br /> |
| `lastError` _string_ | LastError contains a human-readable description of the last error encountered |  | Optional: \{\} <br /> |


#### HomeAssistantSpec



HomeAssistantSpec defines the desired state of HomeAssistant.



_Appears in:_
- [HomeAssistant](#homeassistant)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `version` _string_ | Version is the Home Assistant version/tag to deploy (e.g., "2024.1.0", "stable", "latest") | stable | Optional: \{\} <br /> |
| `image` _string_ | Image allows overriding the default Home Assistant image | ghcr.io/home-assistant/home-assistant | Optional: \{\} <br /> |
| `labels` _object (keys:string, values:string)_ | Additional labels for the StatefulSet and Pod. The selector labels<br />app.kubernetes.io/name, app.kubernetes.io/instance, and<br />app.kubernetes.io/managed-by are reserved by the operator. Keys and values<br />must use Kubernetes label syntax. |  | Optional: \{\} <br /> |
| `annotations` _object (keys:string, values:string)_ | Additional annotations for the StatefulSet and Pod. Keys in the<br />ha.homeassistant.io domain are reserved by the operator. Keys must be valid<br />Kubernetes qualified names; annotation values may contain arbitrary text. |  | Optional: \{\} <br /> |
| `storage` _[StorageSpec](#storagespec)_ | Storage configuration for Home Assistant data |  | Optional: \{\} <br /> |
| `additionalVolumes` _[AdditionalVolumesSpec](#additionalvolumesspec)_ | Additional volumes and mounts for the main Home Assistant container.<br />Every mount name must reference a volume declared here. Names and mount<br />paths managed by the operator are reserved. |  | Optional: \{\} <br /> |
| `resources` _[ResourceRequirements](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#resourcerequirements-v1-core)_ | Resources defines CPU and memory requests/limits |  | Optional: \{\} <br /> |
| `service` _[ServiceSpec](#servicespec)_ | Service configuration for exposing Home Assistant |  | Optional: \{\} <br /> |
| `ingress` _[IngressSpec](#ingressspec)_ | Ingress configuration for external access |  | Optional: \{\} <br /> |
| `gateway` _[GatewaySpec](#gatewayspec)_ | Gateway configures operator-managed Gateway API exposure (HTTPRoute, and<br />optionally a Gateway) for Home Assistant, with optional cert-manager TLS. |  | Optional: \{\} <br /> |
| `timezone` _string_ | Timezone for the Home Assistant instance (e.g., "Europe/Warsaw") | UTC | Optional: \{\} <br /> |
| `secretsFrom` _[SecretReference](#secretreference)_ | SecretsFrom references a Secret containing secrets.yaml<br />The Secret should have a key "secrets.yaml" with the HA secrets |  | Optional: \{\} <br /> |
| `hostNetwork` _boolean_ | HostNetwork enables host networking for the Home Assistant pod.<br />When true, the pod uses the host's network namespace, enabling discovery<br />of IoT devices via mDNS, SSDP, and DHCP on the local network. |  | Optional: \{\} <br /> |
| `bootstrap` _[BootstrapSpec](#bootstrapspec)_ | Bootstrap configures automatic onboarding and API token creation<br />When enabled, the operator will automatically complete the Home Assistant<br />onboarding process and create a long-lived access token for API access |  | Optional: \{\} <br /> |
| `backup` _[BackupSpec](#backupspec)_ | Backup configures automatic backups using Home Assistant's built-in backup system.<br />Requires bootstrap with API token enabled. |  | Optional: \{\} <br /> |
| `disableDefaultTrustedProxies` _boolean_ | DisableDefaultTrustedProxies opts out of the operator's automatic<br />http.trusted_proxies / http.use_x_forwarded_for defaults. When Ingress or<br />Gateway API exposure is enabled, Home Assistant rejects every request<br />through that endpoint with 400 Bad Request until it trusts the proxy<br />forwarding the request. Unless this is set to true, and unless the user<br />has already set these keys themselves in HomeAssistantConfiguration (or<br />manages http: entirely externally, e.g. via an !include tag), the<br />operator injects the RFC1918 private address ranges (10.0.0.0/8,<br />172.16.0.0/12, 192.168.0.0/16) as sensible defaults — this cannot be a<br />reliable autodetection of the real cluster CIDR, only a conservative<br />guess, so this field exists to opt out entirely for clusters where it<br />doesn't apply (e.g. non-RFC1918 pod/service networks, or where other<br />workloads on the pod network should not be trusted to set<br />X-Forwarded-For for the actual Ingress/Gateway proxy). |  | Optional: \{\} <br /> |
| `scheduling` _[SchedulingSpec](#schedulingspec)_ | Scheduling controls where the Home Assistant pod is eligible to run and<br />how it is treated under resource contention, using Kubernetes' own<br />well-tested scheduling primitives directly (node selector, node/pod<br />affinity and anti-affinity, tolerations, topology spread constraints,<br />priority class) rather than a project-specific abstraction. Ships on the<br />stable spec (not spec.alpha.*): the operator only passes these fields<br />through to the generated pod template unchanged, it does not implement<br />any new scheduling behavior of its own. |  | Optional: \{\} <br /> |
| `initContainers` _[UserInitContainer](#userinitcontainer) array_ | InitContainers run after the operator-managed init containers and before<br />Home Assistant starts. Volume mounts can reference pod volumes including<br />config and volumes declared in spec.additionalVolumes.<br />Names must be unique and must not use operator-reserved names. |  | MaxItems: 32 <br />Optional: \{\} <br /> |
| `alpha` _[AlphaSpec](#alphaspec)_ | Alpha groups experimental, unstable fields. Fields here may change or be<br />removed without a deprecation notice. |  | Optional: \{\} <br /> |


#### HomeAssistantStatus



HomeAssistantStatus defines the observed state of HomeAssistant.



_Appears in:_
- [HomeAssistant](#homeassistant)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `phase` _[HomeAssistantPhase](#homeassistantphase)_ | Phase represents the current lifecycle phase of the HomeAssistant instance |  | Enum: [Pending Running Failed Unknown] <br />Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | Conditions represent the latest available observations of the HomeAssistant state |  | Optional: \{\} <br /> |
| `version` _string_ | Version is the currently deployed Home Assistant version |  | Optional: \{\} <br /> |
| `url` _string_ | URL is the access URL for Home Assistant (if Ingress is enabled) |  | Optional: \{\} <br /> |
| `ready` _boolean_ | Ready indicates if the Home Assistant instance is ready to serve traffic |  | Optional: \{\} <br /> |
| `observedGeneration` _integer_ | ObservedGeneration reflects the generation of the most recently observed HomeAssistant |  | Optional: \{\} <br /> |
| `bootstrap` _[BootstrapStatus](#bootstrapstatus)_ | BootstrapStatus contains the status of the automatic bootstrap process |  | Optional: \{\} <br /> |
| `selfUnbanCount` _integer_ | SelfUnbanCount is the total number of ban-recovery pod restarts. Kept for<br />backwards compatibility; prefer BanRestartWindowCount for limit enforcement. |  | Optional: \{\} <br /> |
| `lastSelfUnban` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | LastSelfUnban is the timestamp of the most recent ban-recovery pod restart. |  | Optional: \{\} <br /> |
| `banRestartWindowStart` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | BanRestartWindowStart is the start of the current ban-recovery sliding window.<br />Nil means no window is active (no ban seen or window has expired). |  | Optional: \{\} <br /> |
| `banRestartWindowCount` _integer_ | BanRestartWindowCount is the number of ban-recovery pod restarts within the<br />current sliding window. When it reaches banRestartMaxCount the operator stops<br />restarting and sets condition BanRecoveryFailed=True. |  | Optional: \{\} <br /> |
| `backup` _[BackupStatus](#backupstatus)_ | Backup contains the latest bounded backup observations. It never contains<br />credentials, backup encryption keys, or a complete operation history. |  | Optional: \{\} <br /> |
| `integrationObservation` _[IntegrationObservation](#integrationobservation)_ | IntegrationObservation is the last successful comparison of top-level<br />integration domains declared in configuration.yaml against the components<br />reported by Home Assistant's GET /api/config while it was running. The<br />field is cleared when no trustworthy current observation is available. |  | Optional: \{\} <br /> |


#### IngressSpec



IngressSpec defines external access configuration.



_Appears in:_
- [HomeAssistantSpec](#homeassistantspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled controls whether an Ingress resource is created | false | Optional: \{\} <br /> |
| `host` _string_ | Host is the hostname for the Ingress (e.g., "ha.example.com") |  | Optional: \{\} <br /> |
| `ingressClassName` _string_ | IngressClassName specifies the Ingress controller to use |  | Optional: \{\} <br /> |
| `tls` _[IngressTLSSpec](#ingresstlsspec)_ | TLS configuration |  | Optional: \{\} <br /> |
| `annotations` _object (keys:string, values:string)_ | Annotations to add to the Ingress resource |  | Optional: \{\} <br /> |


#### IngressTLSSpec



IngressTLSSpec defines TLS configuration for Ingress.



_Appears in:_
- [IngressSpec](#ingressspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled controls whether TLS is enabled | false | Optional: \{\} <br /> |
| `secretName` _string_ | SecretName containing the TLS certificate. When set, it is used as-is<br />(bring-your-own) and takes precedence over IssuerRef. |  | Optional: \{\} <br /> |
| `issuerRef` _[IssuerReference](#issuerreference)_ | IssuerRef references an existing cert-manager Issuer/ClusterIssuer. When<br />set and cert-manager is available, the operator creates a Certificate for<br />the Ingress TLS Secret. Ignored when SecretName is provided. |  | Optional: \{\} <br /> |


#### InitContainerSpec



InitContainerSpec configures the image used for the config-init init container.



_Appears in:_
- [StorageSpec](#storagespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `repository` _string_ | Repository is the container image repository (e.g. "docker.io/library") | docker.io/library | Optional: \{\} <br /> |
| `image` _string_ | Image is the container image name (e.g. "busybox") | busybox | Optional: \{\} <br /> |
| `tag` _string_ | Tag is the container image tag (e.g. "1.36", "latest") | 1.36 | Optional: \{\} <br /> |


#### IntegrationAppliedConfiguration



IntegrationAppliedConfiguration records which configuration the config entry was
created, adopted or last changed with, so that a later change can be narrowed down to
fields. It holds no values.



_Appears in:_
- [HomeAssistantIntegrationStatus](#homeassistantintegrationstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `configHash` _string_ | ConfigHash is the status.configHash this record belongs to. The record is ignored<br />when they differ, which happens after a downgrade of the operator. |  | Optional: \{\} <br /> |
| `fields` _[IntegrationAppliedField](#integrationappliedfield) array_ | Fields lists the fields of spec.configuration and spec.steps. |  | Optional: \{\} <br /> |


#### IntegrationAppliedField



IntegrationAppliedField records one applied field without its value.



_Appears in:_
- [IntegrationAppliedConfiguration](#integrationappliedconfiguration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `stepId` _string_ | StepID is the spec.steps entry of the field. It is empty for spec.configuration. |  | Optional: \{\} <br /> |
| `name` _string_ | Name is the field name, or next_step_id for a menuOption. |  |  |
| `fingerprint` _string_ | Fingerprint changes when the value changes. For a Secret it is the reference and<br />the version of the Secret, for any other value a hash keyed with the API token of<br />Home Assistant. It is empty while it is unknown which value the config entry has.<br />The format is internal to the operator. |  | Optional: \{\} <br /> |


#### IntegrationEntryOrigin

_Underlying type:_ _string_

IntegrationEntryOrigin tells where the config entry of an integration comes from.

_Validation:_
- Enum: [Created Adopted]

_Appears in:_
- [HomeAssistantIntegrationStatus](#homeassistantintegrationstatus)

| Field | Description |
| --- | --- |
| `Created` | IntegrationEntryCreated marks a config entry created by this resource's Config Flow.<br /> |
| `Adopted` | IntegrationEntryAdopted marks a config entry that already existed in Home Assistant.<br /> |


#### IntegrationFileSecretKeyRef



IntegrationFileSecretKeyRef references a file stored in a specific Kubernetes Secret key.



_Appears in:_
- [IntegrationValue](#integrationvalue)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the Secret. |  | MinLength: 1 <br /> |
| `key` _string_ | Key within the Secret containing the file bytes. |  | MinLength: 1 <br /> |
| `fileName` _string_ | FileName is the name presented to Home Assistant. Defaults to Key when omitted. |  | Optional: \{\} <br /> |


#### IntegrationFlowAttempt



IntegrationFlowAttempt records a flow that did not create a config entry or, while
the status has an entryID, did not change that entry in place. Neither an operator
restart nor an unrelated event repeats it early.
It only applies while both ConfigHash and ObservedGeneration still match.



_Appears in:_
- [HomeAssistantIntegrationStatus](#homeassistantintegrationstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `configHash` _string_ | ConfigHash identifies the configuration, including Secret versions, that was attempted. |  |  |
| `observedGeneration` _integer_ | ObservedGeneration is the generation of the resource that was attempted. |  |  |
| `outcomeUnknown` _boolean_ | OutcomeUnknown is true when Home Assistant may have created a config entry without<br />the operator learning its ID, or may have changed the existing one. The flow is then<br />neither retried nor is an entry adopted until the spec or a referenced Secret changes. |  | Optional: \{\} <br /> |
| `refused` _boolean_ | Refused is true when Home Assistant received these values for the existing config<br />entry and did not apply them. The entry is then kept until the spec or a referenced<br />Secret changes, even if it turns out that it cannot be changed in place. |  | Optional: \{\} <br /> |
| `failures` _integer_ | Failures counts the failed flows for this configuration. |  | Optional: \{\} <br /> |
| `nextAttemptTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | NextAttemptTime is the earliest time of the next flow. |  | Optional: \{\} <br /> |
| `previousEntryRemoved` _boolean_ | PreviousEntryRemoved is true when the config entry this flow is meant to replace no<br />longer exists, whether the operator or someone else deleted it. |  | Optional: \{\} <br /> |
| `reason` _string_ | Reason is the Ready condition reason of the failure. |  | Optional: \{\} <br /> |
| `message` _string_ | Message is the Ready condition message of the failure. |  | Optional: \{\} <br /> |


#### IntegrationFlowStep



IntegrationFlowStep answers one Config Flow step, identified by its step_id.
A step with menuOption answers a menu; any other step answers a form with its
configuration, and a step with neither field submits a form that has no fields.



_Appears in:_
- [HomeAssistantIntegrationSpec](#homeassistantintegrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `stepId` _string_ | StepID is the Config Flow step_id this entry answers (e.g. "user", "setup_tcp"). |  | MaxLength: 255 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `menuOption` _string_ | MenuOption is the menu option to choose when the step is a menu (sent as next_step_id). |  | MinLength: 1 <br />Optional: \{\} <br /> |
| `configuration` _object (keys:string, values:[IntegrationValue](#integrationvalue))_ | Configuration contains the fields submitted when the step is a form.<br />Omit it to submit a form that has no fields. |  | Optional: \{\} <br /> |


#### IntegrationObservation



IntegrationObservation records one successful check of YAML integration
domains declared in the generated configuration.yaml.



_Appears in:_
- [HomeAssistantStatus](#homeassistantstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `configHash` _string_ | ConfigHash is the SHA-256 hash of the configuration.yaml content compared. |  |  |
| `declared` _string array_ | Declared contains the sorted top-level integration domains declared in<br />configuration.yaml. |  | Optional: \{\} <br /> |
| `missing` _string array_ | Missing contains the sorted declared domains absent from the running<br />instance's GET /api/config components list. |  | Optional: \{\} <br /> |
| `podUID` _string_ | PodUID is the UID of the Home Assistant pod that produced this<br />observation. A replacement pod invalidates the stored comparison. |  |  |
| `containerID` _string_ | ContainerID is the identity of the running home-assistant container that<br />produced this observation. A container restart in the same pod invalidates<br />the stored comparison. |  |  |
| `observedGeneration` _integer_ | ObservedGeneration is the HomeAssistant generation observed for this check. |  |  |


#### IntegrationSecretKeyRef



IntegrationSecretKeyRef references a specific key within a Kubernetes Secret



_Appears in:_
- [IntegrationValue](#integrationvalue)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the Secret |  | MinLength: 1 <br /> |
| `key` _string_ | Key within the Secret |  | MinLength: 1 <br /> |


#### IntegrationValue



IntegrationValue holds a plain text value, a JSON value, a text Secret reference, or a file Secret reference.
Exactly one source must be set.



_Appears in:_
- [HomeAssistantIntegrationSpec](#homeassistantintegrationspec)
- [IntegrationFlowStep](#integrationflowstep)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `value` _string_ | Value is a plain text configuration value sent as a string to the Config Flow API. |  | Optional: \{\} <br /> |
| `jsonValue` _string_ | JSONValue is a JSON-encoded value that will be parsed and sent as a native JSON<br />object to the Config Flow API. Use this for fields that expect a dictionary or<br />array (e.g. location: '\{"latitude": 54.17, "longitude": 18.55\}'). |  | Optional: \{\} <br /> |
| `secretKeyRef` _[IntegrationSecretKeyRef](#integrationsecretkeyref)_ | SecretKeyRef references a key in a Kubernetes Secret |  | Optional: \{\} <br /> |
| `fileSecretKeyRef` _[IntegrationFileSecretKeyRef](#integrationfilesecretkeyref)_ | FileSecretKeyRef references binary file content in a Kubernetes Secret.<br />The operator uploads it only when the corresponding Home Assistant flow field accepts a file. |  | Optional: \{\} <br /> |


#### IssuerReference



IssuerReference references a cert-manager Issuer or ClusterIssuer. The
operator only references issuers — it never creates application issuers.



_Appears in:_
- [GatewaySpec](#gatewayspec)
- [IngressTLSSpec](#ingresstlsspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the Issuer/ClusterIssuer. |  |  |
| `kind` _string_ | Kind of the issuer. | Issuer | Enum: [Issuer ClusterIssuer] <br />Optional: \{\} <br /> |
| `group` _string_ | Group of the issuer API. | cert-manager.io | Optional: \{\} <br /> |


#### LocationConfig



LocationConfig defines location settings for Home Assistant onboarding



_Appears in:_
- [BootstrapSpec](#bootstrapspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the location name (e.g., "Home", "Warsaw") |  | Optional: \{\} <br /> |
| `latitude` _string_ | Latitude in decimal degrees (e.g., "52.2297") |  | Pattern: `^-?([0-8]?[0-9](\.[0-9]+)?\|90(\.0+)?)$` <br />Optional: \{\} <br /> |
| `longitude` _string_ | Longitude in decimal degrees (e.g., "21.0122") |  | Pattern: `^-?(1[0-7][0-9](\.[0-9]+)?\|[0-9]{1,2}(\.[0-9]+)?\|180(\.0+)?)$` <br />Optional: \{\} <br /> |
| `elevation` _integer_ | Elevation in meters |  | Optional: \{\} <br /> |
| `unitSystem` _string_ | UnitSystem defines the unit system ("metric" or "us_customary") | metric | Enum: [metric us_customary] <br />Optional: \{\} <br /> |
| `currency` _string_ | Currency is the ISO 4217 currency code (e.g., "USD", "EUR", "PLN") |  | Optional: \{\} <br /> |
| `country` _string_ | Country is an ISO 3166-1 alpha-2 code from Home Assistant 2026.10.3 COUNTRIES.<br />Source: https://github.com/home-assistant/core/blob/2026.10.3/homeassistant/generated/countries.py<br />Keep this enum aligned with COUNTRIES when updating the supported HA version.<br />An explicit homeassistant.country in HomeAssistantConfiguration takes precedence. |  | Enum: [AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS YE YT ZA ZM ZW] <br />Optional: \{\} <br /> |
| `timeZone` _string_ | TimeZone is the IANA timezone (e.g., "Europe/Warsaw", "America/New_York")<br />If not specified, uses spec.timezone |  | Optional: \{\} <br /> |


#### LoggerConfig



LoggerConfig defines logging component configuration



_Appears in:_
- [HomeAssistantConfigurationSpec](#homeassistantconfigurationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `defaultLevel` _string_ | DefaultLevel is the default logging level (DEBUG, INFO, WARNING, ERROR, CRITICAL) | INFO | Optional: \{\} <br /> |
| `logs` _object (keys:string, values:string)_ | Logs is a map of component names to their logging levels<br />Example: \{"homeassistant.core": "DEBUG", "homeassistant.components.mqtt": "DEBUG"\} |  | Optional: \{\} <br /> |


#### MQTTConfig



MQTTConfig defines MQTT component configuration



_Appears in:_
- [HomeAssistantConfigurationSpec](#homeassistantconfigurationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `broker` _string_ | Broker is the MQTT broker address (e.g., "mqtt://localhost:1883") |  | Required: \{\} <br /> |
| `username` _string_ | Username for MQTT authentication |  | Optional: \{\} <br /> |
| `passwordRef` _[SecretKeySelector](#secretkeyselector)_ | PasswordRef references a Secret containing the MQTT password<br />The Secret should have a "password" key |  | Optional: \{\} <br /> |
| `clientID` _string_ | ClientID for MQTT connection |  | Optional: \{\} <br /> |
| `keepAlive` _integer_ | KeepAlive defines MQTT keep-alive interval in seconds | 60 | Optional: \{\} <br /> |


#### MigrationRestoreAlphaSpec



MigrationRestoreAlphaSpec controls the experimental migration-restore gate.



_Appears in:_
- [AlphaSpec](#alphaspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled opts into the experimental restore workload preparation. | false | Optional: \{\} <br /> |


#### NetworkPolicyAlphaSpec



NetworkPolicyAlphaSpec configures the (alpha) NetworkPolicy created for the
Home Assistant pod.



_Appears in:_
- [AlphaSpec](#alphaspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled controls whether the operator creates a NetworkPolicy for the<br />Home Assistant pod, restricting ingress to the operator's namespace and<br />the Home Assistant namespace on the Service port. Egress is left<br />unrestricted (Home Assistant needs broad, unpredictable egress to IoT<br />devices, cloud APIs, and MQTT brokers).<br />NetworkPolicy operates on pod IPs — it does not restrict traffic<br />arriving via the host network interface. Combining this with<br />spec.hostNetwork: true gives only partial isolation.<br />Deliberately without omitempty: this field represents explicit user<br />intent, and the spec.alpha lifecycle plans to flip its default to true<br />in a later phase — omitempty would let an explicit false be dropped and<br />silently re-defaulted to true by the API server once that happens. | false | Optional: \{\} <br /> |


#### OperatorAccountSpec



OperatorAccountSpec configures the dedicated runtime identity and explicit recovery.



_Appears in:_
- [BootstrapSpec](#bootstrapspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `mode` _string_ | Mode preserves legacy administrator tokens unless dedicated is explicitly selected.<br />The legacy value is deprecated since v1.7.0 and scheduled for removal in v2.0.0.<br />Migrate existing installations to dedicated before upgrading to v2.0.0. | legacy | Enum: [legacy dedicated] <br />Optional: \{\} <br /> |
| `tokenSecretName` _string_ | TokenSecretName names the managed Opaque Secret in the HomeAssistant namespace. |  | MaxLength: 253 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` <br />Optional: \{\} <br /> |
| `recoveryRequestID` _string_ | RecoveryRequestID authorizes one recovery using the retained bootstrap owner credential.<br />Change it to a new non-empty value to request another attempt. |  | MaxLength: 128 <br />Optional: \{\} <br /> |


#### OperatorAccountStatus



OperatorAccountStatus describes the managed runtime identity.



_Appears in:_
- [BootstrapStatus](#bootstrapstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `userID` _string_ | UserID identifies the dedicated Home Assistant user. |  | Optional: \{\} <br /> |
| `tokenSecretName` _string_ | TokenSecretName identifies the verified token Secret. |  | Optional: \{\} <br /> |
| `tokenSecretNamespace` _string_ | TokenSecretNamespace is always the HomeAssistant namespace. |  | Optional: \{\} <br /> |
| `phase` _string_ | Phase is Provisioning, Verified, or Failed. |  | Optional: \{\} <br /> |
| `capability` _string_ | Capability describes the explicit Home Assistant role. |  | Optional: \{\} <br /> |
| `migrationPhase` _string_ | MigrationPhase is Provisioning or Completed during legacy adoption. |  | Optional: \{\} <br /> |
| `legacySecretName` _string_ | LegacySecretName identifies the retained administrator-derived token Secret. |  | Optional: \{\} <br /> |
| `lastRecoveryRequestID` _string_ | LastRecoveryRequestID projects the durable managed-Secret annotation. |  | Optional: \{\} <br /> |
| `recoveryResult` _string_ | RecoveryResult is Succeeded, Failed, or empty when no request was observed. |  | Optional: \{\} <br /> |


#### RecorderConfig



RecorderConfig defines recorder (database) component configuration



_Appears in:_
- [HomeAssistantConfigurationSpec](#homeassistantconfigurationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled controls if the recorder is enabled | true | Optional: \{\} <br /> |
| `database` _string_ | Database URL for the recorder (e.g., "postgresql://user:pass@host/db")<br />If not specified, uses SQLite with default path.<br />Mutually exclusive with DatabaseSecretRef; DatabaseSecretRef takes precedence. |  | Optional: \{\} <br /> |
| `databaseSecretRef` _[SecretKeySelector](#secretkeyselector)_ | DatabaseSecretRef references a Secret containing the database URL.<br />The resolved value is written as plain text into configuration.yaml,<br />avoiding the !secret tag which is stripped by the YAML round-trip.<br />Takes precedence over Database if both are set.<br />The Secret must be in the same namespace as the HomeAssistant CR. |  | Optional: \{\} <br /> |
| `purgeKeepDays` _integer_ | PurgeKeepDays specifies how many days of history to keep | 30 | Minimum: 1 <br />Optional: \{\} <br /> |


#### RemovedNativeTLSSpec



RemovedNativeTLSSpec intentionally has no supported fields. Its presence is
rejected by AlphaSpec validation; supported HTTPS is configured at the edge.



_Appears in:_
- [AlphaSpec](#alphaspec)



#### SceneEntity



SceneEntity represents a single entity (device) in a scene with its desired state



_Appears in:_
- [HomeAssistantSceneSpec](#homeassistantscenespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `entity_id` _string_ | EntityID is the Home Assistant entity identifier in format domain.object_id<br />Examples: light.living_room, switch.fan, climate.bedroom |  | Pattern: `^[a-z_]+\.[a-z0-9_]+$` <br />Required: \{\} <br /> |
| `state` _string_ | State is the desired state for this entity<br />Examples: "on", "off", numeric values |  | Required: \{\} <br /> |
| `attributes` _[RawExtension](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#rawextension-runtime-pkg)_ | Attributes contains additional entity-specific attributes<br />Examples: brightness, color_temp, rgb_color for lights<br />This is a flexible structure that accepts any valid Home Assistant entity attributes |  | Type: object <br />Optional: \{\} <br /> |


#### SchedulingSpec



SchedulingSpec declares Kubernetes-native pod scheduling constraints for
the Home Assistant pod. Every field is optional and copied verbatim onto
the generated StatefulSet's pod template; leaving all of them unset
preserves today's freely-schedulable, default-priority behavior.



_Appears in:_
- [HomeAssistantSpec](#homeassistantspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `nodeSelector` _object (keys:string, values:string)_ | NodeSelector restricts the pod to nodes matching all of these labels. |  | Optional: \{\} <br /> |
| `affinity` _[Affinity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#affinity-v1-core)_ | Affinity declares node affinity/anti-affinity and pod<br />affinity/anti-affinity rules, using Kubernetes' own Affinity semantics<br />unchanged. Both node-level placement (e.g. "prefer nodes with local<br />NVMe storage") and pod-level positioning relative to other workloads<br />(e.g. "never share a node with this other deployment") are expressed<br />through this single field, matching how corev1.Affinity itself groups<br />NodeAffinity/PodAffinity/PodAntiAffinity together. |  | Optional: \{\} <br /> |
| `tolerations` _[Toleration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#toleration-v1-core) array_ | Tolerations allows the pod to be scheduled onto nodes with matching<br />taints that would otherwise repel it. |  | Optional: \{\} <br /> |
| `topologySpreadConstraints` _[TopologySpreadConstraint](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#topologyspreadconstraint-v1-core) array_ | TopologySpreadConstraints spreads the pod across topology domains<br />(zones, nodes, or any other node label), using Kubernetes' own<br />TopologySpreadConstraint semantics unchanged. Each constraint counts<br />pods matching its labelSelector when the scheduler decides where to<br />place the Home Assistant pod, e.g. spreading the pods of several related<br />HomeAssistant instances across zones when they share a label selector.<br />labelSelector is required by<br />Kubernetes, so the operator's schema rejects a constraint without one. |  | Optional: \{\} <br /> |
| `priorityClassName` _string_ | PriorityClassName assigns a PriorityClass to the pod, influencing<br />scheduling preemption and eviction order under resource contention.<br />Must name an existing PriorityClass — validated at admission time. |  | Optional: \{\} <br /> |


#### ScriptAction



ScriptAction defines an action to be executed by the script
This is a flexible structure that accepts any valid Home Assistant action configuration



_Appears in:_
- [HomeAssistantScriptSpec](#homeassistantscriptspec)



#### ScriptField



ScriptField defines an input parameter for the script
This is a flexible structure that accepts any valid Home Assistant field configuration



_Appears in:_
- [HomeAssistantScriptSpec](#homeassistantscriptspec)



#### ScriptMode

_Underlying type:_ _string_

ScriptMode defines how the script should behave when called again while already running

_Validation:_
- Enum: [single restart queued parallel]

_Appears in:_
- [HomeAssistantScriptSpec](#homeassistantscriptspec)

| Field | Description |
| --- | --- |
| `single` | ScriptModeSingle - Do not start a new run, issue a warning<br /> |
| `restart` | ScriptModeRestart - Stop previous runs and start a new one<br /> |
| `queued` | ScriptModeQueued - Queue runs in order, sequential execution guaranteed<br /> |
| `parallel` | ScriptModeParallel - Launch independent concurrent runs<br /> |


#### SecretKeyReference



SecretKeyReference defines a reference to a specific key in a Kubernetes Secret.



_Appears in:_
- [HomeAssistantSecretsSpec](#homeassistantsecretsspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the Secret |  | Required: \{\} <br /> |
| `keys` _string array_ | Keys to extract from the Secret. If empty, all keys will be included. |  | Optional: \{\} <br /> |


#### SecretKeySelector



SecretKeySelector selects a Secret and an optional key



_Appears in:_
- [MQTTConfig](#mqttconfig)
- [RecorderConfig](#recorderconfig)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the Secret |  | Required: \{\} <br /> |
| `key` _string_ | Key in the Secret (if not specified, defaults to "password" or "value") |  | Optional: \{\} <br /> |


#### SecretReference



SecretReference references a Secret for sensitive data



_Appears in:_
- [HomeAssistantSpec](#homeassistantspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the Secret |  |  |


#### ServiceSpec



ServiceSpec defines how Home Assistant is exposed within the cluster.



_Appears in:_
- [HomeAssistantSpec](#homeassistantspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `type` _[ServiceType](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#servicetype-v1-core)_ | Type of Kubernetes Service (ClusterIP, NodePort, LoadBalancer) | ClusterIP | Enum: [ClusterIP NodePort LoadBalancer] <br />Optional: \{\} <br /> |
| `port` _integer_ | Port for the Home Assistant web UI | 8123 | Optional: \{\} <br /> |
| `nodePort` _integer_ | NodePort for NodePort service type (optional, auto-assigned if not set) |  | Optional: \{\} <br /> |


#### StorageSpec



StorageSpec defines storage configuration for Home Assistant.



_Appears in:_
- [HomeAssistantSpec](#homeassistantspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `size` _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#quantity-resource-core)_ | Size of the persistent volume (e.g., "5Gi", "10Gi") | 5Gi | Optional: \{\} <br /> |
| `storageClassName` _string_ | StorageClassName for the PVC. If empty, uses cluster default. |  | Optional: \{\} <br /> |
| `accessMode` _[PersistentVolumeAccessMode](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#persistentvolumeaccessmode-v1-core)_ | AccessMode for the PVC | ReadWriteOnce | Optional: \{\} <br /> |
| `retainPVC` _boolean_ | RetainPVC controls whether the PVC survives deletion of the HomeAssistant CR.<br />When true, no ownerReference is set on the PVC — it will not be garbage-collected<br />when the CR is deleted (e.g. by FluxCD reconciliation), preventing accidental data loss.<br />When false (default), the PVC is owned by the CR and deleted together with it. | false | Optional: \{\} <br /> |
| `initContainer` _[InitContainerSpec](#initcontainerspec)_ | InitContainer configures the init container that pre-creates required YAML files<br />(automations.yaml, scenes.yaml, scripts.yaml) on the PVC before Home Assistant starts.<br />This prevents HA from entering recovery mode when the !include directives are present<br />but the files do not yet exist. |  | Optional: \{\} <br /> |


#### UserInitContainer



UserInitContainer describes a user-provided initialization step.



_Appears in:_
- [HomeAssistantSpec](#homeassistantspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the Kubernetes container name. |  | MaxLength: 63 <br />MinLength: 1 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` <br /> |
| `image` _string_ | Image is the container image. |  | MinLength: 1 <br /> |
| `imagePullPolicy` _[PullPolicy](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#pullpolicy-v1-core)_ | ImagePullPolicy defaults to IfNotPresent. |  | Enum: [Always IfNotPresent Never] <br />Optional: \{\} <br /> |
| `command` _string array_ | Command overrides the image entrypoint. |  | Optional: \{\} <br /> |
| `args` _string array_ | Args overrides the image arguments. |  | Optional: \{\} <br /> |
| `env` _[EnvVar](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#envvar-v1-core) array_ | Env defines environment variables. |  | Optional: \{\} <br /> |
| `volumeMounts` _[VolumeMount](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#volumemount-v1-core) array_ | VolumeMounts references volumes in the Home Assistant pod. |  | Optional: \{\} <br /> |
| `resources` _[ResourceRequirements](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#resourcerequirements-v1-core)_ | Resources defines resource requests and limits. |  | Optional: \{\} <br /> |



## ha.homeassistant.io/v1alpha1

Package v1alpha1 contains API Schema definitions for the ha v1alpha1 API group.
Resources in this package are experimental: fields may change shape or be
removed in a minor release, with no deprecation period. That is the trade-off
for shipping a capability whose real-world behaviour cannot be settled by
tests alone; it graduates to a stable group once it has been exercised on
hardware the maintainers do not have.

### Resource Types
- [HomeAssistantDashboard](#homeassistantdashboard)
- [HomeAssistantDashboardList](#homeassistantdashboardlist)
- [HomeAssistantMigration](#homeassistantmigration)
- [HomeAssistantMigrationList](#homeassistantmigrationlist)



#### ConfigMapKeyReference



ConfigMapKeyReference identifies one dashboard definition in a ConfigMap in
the same namespace as the HomeAssistantDashboard.



_Appears in:_
- [HomeAssistantDashboardSpec](#homeassistantdashboardspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the name of the ConfigMap. |  | MinLength: 1 <br />Required: \{\} <br /> |
| `key` _string_ | Key is the ConfigMap data key containing the complete dashboard YAML document. |  | MinLength: 1 <br />Required: \{\} <br /> |


#### HomeAssistantDashboard



HomeAssistantDashboard is the Schema for a storage-mode Home Assistant Lovelace dashboard.



_Appears in:_
- [HomeAssistantDashboardList](#homeassistantdashboardlist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1alpha1` | | |
| `kind` _string_ | `HomeAssistantDashboard` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[HomeAssistantDashboardSpec](#homeassistantdashboardspec)_ |  |  |  |
| `status` _[HomeAssistantDashboardStatus](#homeassistantdashboardstatus)_ |  |  |  |


#### HomeAssistantDashboardList



HomeAssistantDashboardList contains a list of HomeAssistantDashboard.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1alpha1` | | |
| `kind` _string_ | `HomeAssistantDashboardList` | | |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[HomeAssistantDashboard](#homeassistantdashboard) array_ |  |  |  |


#### HomeAssistantDashboardSpec



HomeAssistantDashboardSpec defines the desired state of a storage-mode
Home Assistant Lovelace dashboard.



_Appears in:_
- [HomeAssistantDashboard](#homeassistantdashboard)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `homeAssistantRef` _[HomeAssistantReference](#homeassistantreference)_ | HomeAssistantRef references the HomeAssistant instance that owns this dashboard. |  | Required: \{\} <br /> |
| `title` _string_ | Title is the title displayed for the dashboard. |  | MinLength: 1 <br />Required: \{\} <br /> |
| `urlPath` _string_ | URLPath is the unique Home Assistant path for a named dashboard. It is<br />omitted when DefaultDashboard explicitly selects the default dashboard. |  | Pattern: `^[a-z0-9]+(?:-[a-z0-9]+)*$` <br />Optional: \{\} <br /> |
| `defaultDashboard` _boolean_ | DefaultDashboard explicitly selects Home Assistant's default storage dashboard. | false | Optional: \{\} <br /> |
| `icon` _string_ | Icon is an optional Material Design Icons icon displayed in the sidebar. |  | Optional: \{\} <br /> |
| `showInSidebar` _boolean_ | ShowInSidebar controls whether Home Assistant displays this dashboard in its sidebar. | true | Optional: \{\} <br /> |
| `requireAdmin` _boolean_ | RequireAdmin restricts the dashboard to Home Assistant administrators. | false | Optional: \{\} <br /> |
| `inline` _string_ | Inline is the complete YAML dashboard definition.<br />Exactly one of Inline and ConfigMapKeyRef is required. |  | Optional: \{\} <br /> |
| `configMapKeyRef` _[ConfigMapKeyReference](#configmapkeyreference)_ | ConfigMapKeyRef selects the ConfigMap key containing the complete YAML<br />dashboard definition. The ConfigMap must be in this resource's namespace.<br />Exactly one of Inline and ConfigMapKeyRef is required. |  | Optional: \{\} <br /> |


#### HomeAssistantDashboardStatus



HomeAssistantDashboardStatus defines the observed state of HomeAssistantDashboard.



_Appears in:_
- [HomeAssistantDashboard](#homeassistantdashboard)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `dashboardID` _string_ | DashboardID is Home Assistant's identifier for the dashboard. |  | Optional: \{\} <br /> |
| `urlPath` _string_ | URLPath is the effective Home Assistant dashboard path, including lovelace<br />for the default dashboard. |  | Optional: \{\} <br /> |
| `sourceHash` _string_ | SourceHash is the hash of the dashboard definition and metadata last saved to Home Assistant. |  | Optional: \{\} <br /> |
| `lastError` _string_ | LastError contains the most recent reconciliation error and is cleared after success. |  | Optional: \{\} <br /> |
| `observedGeneration` _integer_ | ObservedGeneration reflects the generation most recently reconciled. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | Conditions represent the latest available observations of the dashboard state. |  | Optional: \{\} <br /> |


#### HomeAssistantMigration



HomeAssistantMigration records the intent and observed state of an experimental migration.



_Appears in:_
- [HomeAssistantMigrationList](#homeassistantmigrationlist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1alpha1` | | |
| `kind` _string_ | `HomeAssistantMigration` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[HomeAssistantMigrationSpec](#homeassistantmigrationspec)_ | Spec holds the durable migration intent and execution records. |  |  |
| `status` _[HomeAssistantMigrationStatus](#homeassistantmigrationstatus)_ | Status reports rebuildable observations of the migration. |  |  |


#### HomeAssistantMigrationList



HomeAssistantMigrationList contains a list of migrations.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `ha.homeassistant.io/v1alpha1` | | |
| `kind` _string_ | `HomeAssistantMigrationList` | | |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[HomeAssistantMigration](#homeassistantmigration) array_ | Items contains the migrations in this list. |  |  |


#### HomeAssistantMigrationSpec



HomeAssistantMigrationSpec is durable intent for one migration. It never stores
tokens, recovery keys, archive contents, or a decision only in status.



_Appears in:_
- [HomeAssistantMigration](#homeassistantmigration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `executionProtocol` _string_ | ExecutionProtocol has no default: legacy operations cannot be upgraded implicitly. |  | Enum: [v1] <br /> |
| `executionRequests` _[MigrationExecutionRequest](#migrationexecutionrequest) array_ | ExecutionRequests contains accepted immutable snapshots of stage inputs.<br />A request does not by itself prove the stage was executed. |  | MaxItems: 3 <br /> |
| `executionAttempts` _[MigrationExecutionAttempt](#migrationexecutionattempt) array_ | ExecutionAttempts records stage attempts to prevent unsafe replay. |  | MaxItems: 3 <br /> |
| `executionDispatches` _[MigrationExecutionAttempt](#migrationexecutionattempt) array_ | ExecutionDispatches prevents a lost receipt from reopening a POST permit. |  | MaxItems: 3 <br /> |
| `retryOf` _[MigrationRetryOrigin](#migrationretryorigin)_ | RetryOf binds an explicitly acknowledged new operation to its original<br />attempt. The original operation and its evidence remain untouched. |  | Optional: \{\} <br /> |
| `proxyCredentialBinding` _[MigrationProxyCredentialBinding](#migrationproxycredentialbinding)_ | ProxyCredentialBinding pins operational TLS material without its values. |  | Optional: \{\} <br /> |
| `sourceID` _string_ | SourceID identifies the migration source and is immutable. |  | MaxLength: 2048 <br /> |
| `sourceEndpoint` _string_ | SourceEndpoint is the endpoint observed in the approved scan, without credentials. |  |  |
| `target` _[MigrationTarget](#migrationtarget)_ | Target identifies the destination HomeAssistant resource and its UID. |  |  |
| `reportID` _string_ | ReportID identifies the approved source scan report. |  | MaxLength: 128 <br /> |
| `backupScopeDigest` _string_ | BackupScopeDigest is the redacted scope observed in the approved report.<br />It must be rechecked against the source before any backup is submitted. |  | Optional: \{\} <br /> |
| `sourceTokenSecretRef` _[SecretKeySelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#secretkeyselector-v1-core)_ | SourceTokenSecretRef identifies the source API token without storing its<br />value in the migration operation. The Secret is in this namespace. |  | Optional: \{\} <br /> |
| `targetVerificationCredential` _[MigrationSecretIdentity](#migrationsecretidentity)_ | TargetVerificationCredential pins an independently supplied target token<br />without placing its value in the operation. |  | Optional: \{\} <br /> |
| `recoveryKeySecretRef` _[SecretKeySelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#secretkeyselector-v1-core)_ | RecoveryKeySecretRef identifies the separately stored backup recovery key.<br />The value is never copied to the migration object or its status. |  | Optional: \{\} <br /> |
| `sourceWorkload` _[MigrationSourceWorkload](#migrationsourceworkload)_ | SourceWorkload is optional for external sources. When present, it must be<br />stopped and have no running or terminating selected Pods before cutover. |  | Optional: \{\} <br /> |
| `archive` _[MigrationArchive](#migrationarchive)_ | Archive and RestoreScopeDigest bind the destructive restore approval to<br />one exact archive and declared restore scope. |  | Optional: \{\} <br /> |
| `restoreScopeDigest` _string_ | RestoreScopeDigest identifies the restore scope bound to the archive approval. |  | Optional: \{\} <br /> |
| `approvals` _[MigrationApproval](#migrationapproval) array_ | Approvals records user decisions bound to the reviewed operation inputs. |  | MaxItems: 16 <br /> |
| `archiveStorage` _[MigrationArchiveStorage](#migrationarchivestorage)_ | ArchiveStorage identifies the archive PVC and descriptor used by the operation. |  |  |
| `verification` _[MigrationVerificationItem](#migrationverificationitem) array_ | Verification lists the non-secret items to check after restoring the target. |  | MaxItems: 256 <br /> |
| `resolutions` _[MigrationResolution](#migrationresolution) array_ | Resolutions records decisions about ambiguous execution requests. |  | MaxItems: 64 <br /> |
| `cancelRequested` _boolean_ | CancelRequested asks the controller to stop owned local work; it does not<br />undo an accepted external request or restore the source. |  |  |


#### HomeAssistantMigrationStatus



HomeAssistantMigrationStatus contains only observations that can be rebuilt.



_Appears in:_
- [HomeAssistantMigration](#homeassistantmigration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `phase` _string_ | Phase is the observed migration lifecycle state. |  |  |
| `execution` _[MigrationExecutionStatus](#migrationexecutionstatus)_ | Execution contains rebuildable, non-secret observations for user-facing<br />migration tooling. It is deliberately not an authorization boundary:<br />requests, attempts, dispatches and approvals remain in spec. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | Conditions report the observed readiness, progress and degradation states. |  | Optional: \{\} <br /> |


#### HomeAssistantReference



HomeAssistantReference references the HomeAssistant instance a dashboard targets.



_Appears in:_
- [HomeAssistantDashboardSpec](#homeassistantdashboardspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the HomeAssistant resource. |  | MinLength: 1 <br />Required: \{\} <br /> |


#### MigrationApproval



MigrationApproval binds a user decision to the exact observed operation inputs.



_Appears in:_
- [HomeAssistantMigrationSpec](#homeassistantmigrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `id` _string_ | ID identifies the action being approved. |  | MaxLength: 64 <br /> |
| `operationUID` _string_ | OperationUID binds new execution approvals to the operation reviewed.<br />Historical approvals without it remain readable but cannot authorise a<br />new backup dispatch without an explicit renewed approval. |  | MaxLength: 128 <br /> |
| `digest` _string_ | Digest identifies the reviewed report or decision associated with the approval. |  | MaxLength: 128 <br /> |
| `targetUID` _string_ | TargetUID binds the approval to the target HomeAssistant UID. |  | MaxLength: 128 <br /> |
| `archiveDigest` _string_ | ArchiveDigest binds a restore approval to the selected archive. |  | MaxLength: 128 <br /> |
| `verificationDigest` _string_ | VerificationDigest binds the approved non-secret verification set. |  | MaxLength: 71 <br />Pattern: `^sha256:[a-f0-9]{64}$` <br /> |
| `scopeDigest` _string_ | ScopeDigest binds the approval to the reviewed backup or restore scope. |  | MaxLength: 128 <br /> |
| `sourceUID` _string_ | SourceUID binds the approval to the identified source workload when present. |  | MaxLength: 128 <br /> |
| `approved` _boolean_ | Approved records the user's decision for this action. |  |  |
| `backupCommandAcknowledged` _boolean_ | BackupCommandAcknowledged records explicit consent to an unconfirmed<br />backup creation command. It does not confirm command availability. |  |  |


#### MigrationArchive



MigrationArchive identifies an encrypted native backup without serializing
its contents or recovery key.



_Appears in:_
- [HomeAssistantMigrationSpec](#homeassistantmigrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `backupID` _string_ | BackupID identifies the native backup in Home Assistant. |  |  |
| `agentID` _string_ | AgentID identifies the backup agent holding the archive. |  |  |
| `digest` _string_ | Digest identifies the archive contents used by the migration. |  |  |


#### MigrationArchiveStorage



MigrationArchiveStorage names the independent archive volume and descriptor.



_Appears in:_
- [HomeAssistantMigrationSpec](#homeassistantmigrationspec)
- [MigrationExecutionRequest](#migrationexecutionrequest)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `pvcName` _string_ | PVCName is the name of the independent archive PVC in the migration namespace. |  | MaxLength: 253 <br />MinLength: 1 <br /> |
| `descriptorName` _string_ | DescriptorName is the name of the archive descriptor ConfigMap in the migration namespace. |  | MaxLength: 253 <br />MinLength: 1 <br /> |
| `storageClassName` _string_ | StorageClassName selects the class for an operator-created archive PVC.<br />It is required only when the cluster has zero or multiple default<br />classes. Existing bound PVCs remain validated by ownership and isolation. |  | MaxLength: 253 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### MigrationEvidenceReference



MigrationEvidenceReference only permits a data key of a ConfigMap in this namespace.



_Appears in:_
- [MigrationResolution](#migrationresolution)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | APIVersion is the evidence object's Kubernetes API version, v1. |  | Enum: [v1] <br /> |
| `kind` _string_ | Kind is the evidence object kind, ConfigMap. |  | Enum: [ConfigMap] <br /> |
| `name` _string_ | Name is the ConfigMap name in the migration namespace. |  | MaxLength: 253 <br />MinLength: 1 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` <br /> |
| `uid` _string_ | UID identifies the specific ConfigMap instance. |  | MaxLength: 128 <br />MinLength: 1 <br /> |
| `key` _string_ | Key identifies the ConfigMap data entry containing the evidence. |  | MaxLength: 253 <br />MinLength: 1 <br />Pattern: `^[-._a-zA-Z0-9]+$` <br /> |


#### MigrationExecutionAttempt



MigrationExecutionAttempt prevents lost Jobs or receipts from permitting another POST.



_Appears in:_
- [HomeAssistantMigrationSpec](#homeassistantmigrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `stage` _string_ | Stage identifies the backup, upload or restore stage. |  | Enum: [backup upload restore] <br /> |
| `requestID` _string_ | RequestID identifies the accepted request for the stage. |  | MaxLength: 71 <br />Pattern: `^sha256:[a-f0-9]{64}$` <br /> |


#### MigrationExecutionRequest



MigrationExecutionRequest is an accepted immutable snapshot, not proof of execution.



_Appears in:_
- [HomeAssistantMigrationSpec](#homeassistantmigrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `version` _string_ | Version identifies the request protocol version. |  | Enum: [v1] <br /> |
| `stage` _string_ | Stage identifies the requested backup, upload or restore stage. |  | Enum: [backup upload restore] <br /> |
| `operationUID` _string_ | OperationUID binds the request to the migration object's UID. |  | MaxLength: 128 <br />MinLength: 1 <br /> |
| `requestID` _string_ | RequestID identifies the immutable stage request. |  | MaxLength: 71 <br />Pattern: `^sha256:[a-f0-9]{64}$` <br /> |
| `sourceID` _string_ | SourceID identifies the approved migration source. |  | MaxLength: 2048 <br />MinLength: 1 <br /> |
| `sourceEndpoint` _string_ | SourceEndpoint is the approved source endpoint used by a backup request. |  | MaxLength: 2048 <br /> |
| `reportID` _string_ | ReportID identifies the source scan report bound to the request. |  | MaxLength: 128 <br />MinLength: 1 <br /> |
| `target` _[MigrationTarget](#migrationtarget)_ | Target identifies the destination HomeAssistant and its UID. |  |  |
| `scopeDigest` _string_ | ScopeDigest identifies the approved backup or restore scope. |  | MaxLength: 71 <br />Pattern: `^sha256:[a-f0-9]{64}$` <br /> |
| `verificationDigest` _string_ | VerificationDigest identifies the approved set of post-restore checks. |  | MaxLength: 71 <br />Pattern: `^sha256:[a-f0-9]{64}$` <br /> |
| `backupCommandAcknowledged` _boolean_ | BackupCommandAcknowledged binds a new backup request to the explicit<br />acknowledgement. Legacy accepted requests may omit this field. |  |  |
| `archiveStorage` _[MigrationArchiveStorage](#migrationarchivestorage)_ | ArchiveStorage identifies the archive storage for a backup request. |  |  |
| `sourceToken` _[MigrationSecretIdentity](#migrationsecretidentity)_ | SourceToken pins the source API token Secret for a backup request. |  |  |
| `recoveryKey` _[MigrationSecretIdentity](#migrationsecretidentity)_ | RecoveryKey pins the recovery-key Secret for a backup or restore request. |  |  |
| `archiveRef` _[MigrationObjectReference](#migrationobjectreference)_ | ArchiveRef identifies the archive descriptor for an upload or restore request. |  |  |
| `archiveDigest` _string_ | ArchiveDigest identifies the archive bound to an upload or restore request. |  | MaxLength: 71 <br />Pattern: `^sha256:[a-f0-9]{64}$` <br /> |
| `archivePVCUID` _string_ | ArchivePVCUID identifies the PVC holding the archive for upload or restore. |  | MaxLength: 128 <br />MinLength: 1 <br /> |
| `sourceWorkload` _[MigrationSourceWorkload](#migrationsourceworkload)_ | SourceWorkload identifies the workload whose stop is checked when supplied. |  |  |
| `uploadRequestID` _string_ | UploadRequestID binds a restore request to its accepted upload request. |  | MaxLength: 71 <br />Pattern: `^sha256:[a-f0-9]{64}$` <br /> |


#### MigrationExecutionStatus



MigrationExecutionStatus is a typed projection of execution readiness and
restore verification. Every field can be rebuilt from durable intent and
independently observed evidence.



_Appears in:_
- [HomeAssistantMigrationStatus](#homeassistantmigrationstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `observedGeneration` _integer_ | ObservedGeneration is the migration generation reflected in this status. |  |  |
| `preflight` _[MigrationPreflightStatus](#migrationpreflightstatus)_ | Preflight reports preparation checks and their results. |  |  |
| `verification` _[MigrationVerificationStatus](#migrationverificationstatus)_ | Verification describes the observed restore verification result. |  |  |
| `nextActions` _[MigrationNextAction](#migrationnextaction) array_ | NextActions lists informational actions available to the user. |  |  |


#### MigrationNextAction



MigrationNextAction describes a possible next user-visible action. It is
informational and cannot authorize controller execution by itself.



_Appears in:_
- [MigrationExecutionStatus](#migrationexecutionstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `id` _string_ | ID identifies a possible next action. |  |  |
| `reason` _string_ | Reason explains why the action is suggested. |  |  |


#### MigrationObjectReference



MigrationObjectReference identifies one particular namespaced object.



_Appears in:_
- [MigrationExecutionRequest](#migrationexecutionrequest)
- [MigrationProxyCredentialBinding](#migrationproxycredentialbinding)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the object's name in the migration namespace. |  | MaxLength: 253 <br />MinLength: 1 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` <br /> |
| `uid` _string_ | UID identifies the specific object instance. |  | MaxLength: 128 <br />MinLength: 1 <br /> |


#### MigrationPreflightCheck



MigrationPreflightCheck is a non-secret readiness observation.



_Appears in:_
- [MigrationPreflightStatus](#migrationpreflightstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `id` _string_ | ID identifies the readiness check. |  |  |
| `result` _string_ | Result is the observed check outcome, such as Pass, Fail or Unknown. |  |  |
| `reason` _string_ | Reason gives the machine-readable reason for the result. |  |  |
| `remediation` _string_ | Remediation describes a possible action for the user. |  |  |
| `stage` _string_ | Stage identifies when this check is relevant; older observations may omit it. |  | Enum: [all preparation backup upload restore] <br /> |
| `subjectUID` _string_ | SubjectUID is set only when the observed subject identity was verified. |  | MaxLength: 128 <br /> |


#### MigrationPreflightStatus



MigrationPreflightStatus reports whether all preparation checks are proven.
Unknown is intentionally distinct from Fail: missing evidence is never Pass.



_Appears in:_
- [MigrationExecutionStatus](#migrationexecutionstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `ready` _boolean_ | Ready indicates whether the required preparation checks passed. |  |  |
| `checks` _[MigrationPreflightCheck](#migrationpreflightcheck) array_ | Checks lists the individual readiness observations. |  |  |


#### MigrationProxyCredentialBinding



MigrationProxyCredentialBinding identifies immutable operational credentials
without including private material. It is not proof of network isolation.



_Appears in:_
- [HomeAssistantMigrationSpec](#homeassistantmigrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `version` _string_ | Version identifies the binding protocol version. |  | Enum: [v1] <br /> |
| `requestID` _string_ | RequestID identifies the accepted upload request bound to the credentials. |  | Pattern: `^sha256:[a-f0-9]{64}$` <br /> |
| `bundle` _[MigrationObjectReference](#migrationobjectreference)_ | Bundle identifies the Secret containing the proxy credential bundle. |  |  |
| `bundleResourceVersion` _string_ | BundleResourceVersion pins the observed version of the bundle. |  | MaxLength: 128 <br />MinLength: 1 <br /> |
| `claim` _[MigrationObjectReference](#migrationobjectreference)_ | Claim identifies the ConfigMap binding the credentials to the operation and request. |  |  |


#### MigrationResolution



MigrationResolution records an administrator's decision about an ambiguous request.



_Appears in:_
- [HomeAssistantMigrationSpec](#homeassistantmigrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `version` _string_ | Version identifies the resolution protocol version. |  | Enum: [v1] <br /> |
| `requestID` _string_ | RequestID identifies the accepted request whose outcome is being resolved. |  | MaxLength: 71 <br />Pattern: `^sha256:[a-f0-9]{64}$` <br /> |
| `stage` _string_ | Stage identifies the request stage. |  | Enum: [backup upload restore] <br /> |
| `decision` _string_ | Decision records whether to observe supplied evidence or abort the operation. |  | Enum: [ObserveExternalResult Abort] <br /> |
| `evidenceRef` _[MigrationEvidenceReference](#migrationevidencereference)_ | EvidenceRef identifies the evidence used by an ObserveExternalResult decision. |  |  |


#### MigrationRetryOrigin



MigrationRetryOrigin identifies the original backup attempt; it never
authorises a repeated dispatch on the original operation.



_Appears in:_
- [HomeAssistantMigrationSpec](#homeassistantmigrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the name of the original migration operation. |  | MaxLength: 253 <br />MinLength: 1 <br /> |
| `uid` _string_ | UID is the Kubernetes UID of the original operation. |  | MaxLength: 128 <br />MinLength: 1 <br /> |
| `requestID` _string_ | RequestID identifies the original backup request. |  | MaxLength: 71 <br />Pattern: `^sha256:[a-f0-9]{64}$` <br /> |


#### MigrationSecretIdentity



MigrationSecretIdentity pins credentials without storing their values.



_Appears in:_
- [HomeAssistantMigrationSpec](#homeassistantmigrationspec)
- [MigrationExecutionRequest](#migrationexecutionrequest)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the Secret name in the migration namespace. |  | MaxLength: 253 <br />MinLength: 1 <br /> |
| `key` _string_ | Key is the Secret data key containing the credential. |  | MaxLength: 253 <br />MinLength: 1 <br /> |
| `uid` _string_ | UID identifies the specific Secret object. |  | MaxLength: 128 <br />MinLength: 1 <br /> |
| `resourceVersion` _string_ | ResourceVersion pins the observed version of the Secret. |  | MaxLength: 128 <br />MinLength: 1 <br /> |


#### MigrationSourceWorkload



MigrationSourceWorkload identifies a source workload in the migration's
namespace. The operator observes it but never modifies it.



_Appears in:_
- [HomeAssistantMigrationSpec](#homeassistantmigrationspec)
- [MigrationExecutionRequest](#migrationexecutionrequest)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `kind` _string_ | Kind is the source workload's Kubernetes kind. |  | Enum: [Deployment StatefulSet] <br /> |
| `name` _string_ | Name is the source workload's name in the migration namespace. |  | MaxLength: 253 <br />MinLength: 1 <br /> |
| `uid` _string_ | UID identifies the specific source workload instance. |  | MaxLength: 128 <br />MinLength: 1 <br /> |


#### MigrationTarget



MigrationTarget identifies an immutable HomeAssistant target by name and UID.



_Appears in:_
- [HomeAssistantMigrationSpec](#homeassistantmigrationspec)
- [MigrationExecutionRequest](#migrationexecutionrequest)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the target HomeAssistant resource name in the migration namespace. |  | MaxLength: 253 <br />MinLength: 1 <br /> |
| `uid` _string_ | UID is the Kubernetes UID of that target, binding the operation to this instance. |  | MaxLength: 128 <br />MinLength: 1 <br /> |


#### MigrationVerificationItem



MigrationVerificationItem identifies a non-secret datum to verify after restore.



_Appears in:_
- [HomeAssistantMigrationSpec](#homeassistantmigrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `kind` _string_ | Kind identifies the type of non-secret datum to verify. |  | Enum: [EntityRegistryIdentity IntegrationEntryIdentity TodoItems] <br /> |
| `id` _string_ | ID identifies the datum within the selected kind. |  | MaxLength: 256 <br />MinLength: 1 <br /> |
| `expectedDigest` _string_ | ExpectedDigest identifies the approved non-secret data to compare. |  | MaxLength: 71 <br />Pattern: `^sha256:[a-f0-9]{64}$` <br /> |


#### MigrationVerificationStatus



MigrationVerificationStatus records the exact restore result that may bind
a later resume approval. It never contains projections or credentials.



_Appears in:_
- [MigrationExecutionStatus](#migrationexecutionstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `restoreRequestID` _string_ | RestoreRequestID identifies the restore request that produced this result. |  |  |
| `targetUID` _string_ | TargetUID identifies the target checked after restore. |  |  |
| `archiveDigest` _string_ | ArchiveDigest identifies the archive checked by the restore. |  |  |
| `verificationDigest` _string_ | VerificationDigest identifies the approved set of checks. |  |  |
| `resultDigest` _string_ | ResultDigest identifies the resulting verification evidence. |  |  |
| `accessVerified` _boolean_ | AccessVerified reports whether target access was verified. |  |  |
