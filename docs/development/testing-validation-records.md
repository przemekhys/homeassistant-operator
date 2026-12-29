# Historical test validation records

*For contributors — past validation evidence, not instructions or current support policy.*

These records describe specific runs and environments. They do not establish
current compatibility or prove that a later change passed. See the
[compatibility reference](../reference/compatibility.md) for the support policy
and [testing](testing.md) for current commands.

## Migration validation record

- An isolated **2026.11.0** qualification used Home Assistant Container,
  `backup.local`, a short-lived worker Job and a separate archive PVC. It
  validated the historical `ha-container-2026.11.0-securetar-v3` profile.
  Supervisor Apps, additional folders, external databases and external backup
  agents were not qualified by this run.
- **2026-12-13:** the packaged CLI migration E2E passed on **2026.12.2** in a
  disposable k3d cluster (`HA_VERSION=2026.12.2 make test-e2e-migration-cli`),
  including backup, upload, restore and verification through the operator and
  worker Jobs.
- **2026-12-23**, on migration branch commit `161ba04`, before integration
  with the newer `dev`: a **2026.11.0** run reached `BackupReady` but remained
  `Unknown` before restore and data verification because the fixture's restore
  worker lacked permission to read the target. It was not retried in place.
  After fixing fixture RBAC, a new cluster passed the full packaged CLI scenario
  for **2026.11.0** (307.5 seconds). Separate fresh clusters also passed for
  **2026.12.2** (303.0 seconds) and **2026.10.4** (302.7 seconds). The
  2026.10.4 result does not add that version to the current target allowlist.
- **2026-12-25**, after integration with `dev`: the packaged CLI scenario
  passed for **2026.11.0** with uncommitted changes based on `66a39e8`
  (301.219 seconds). The disposable cluster used an HTTPS source and a
  fixture-specific CA trusted by the CLI, manager and workers. It covered
  backup, upload, restore and restored-data verification. It did not repeat the
  other versions after integration or establish a released artifact.

The branch runs used that checkout's operator and worker images, the packaged
CLI, Home Assistant Container, `backup.local` and fixture-owned resources.
They do not establish compatibility with untested environments.

In a separate archive qualification, the operation reached `BackupReady`,
stopped its disposable source, lost operation status and its descriptor, and
reconstructed readiness by authenticating the same PVC file in a read-only
Job. Instrumented Home Assistant traffic contained exactly one backup
generation request, sent over WebSocket, and no upload or restore. The test
also checked allowed and denied NetworkPolicy clients, blocked source egress
and worker RBAC without Secret list or watch access.

## Migration adoption validation record

Controller tests cover read-only adoption of manually prepared Floor, Area,
Label, Scene, Script and storage Dashboard declarations against simulated Home
Assistant responses. They do not establish end-to-end or version compatibility
for every kind.

On Home Assistant Container **2026.11.0**, a manually prepared Floor was
tested end-to-end for conflict, restart, status reconstruction, disappearance
and safe CR deletion. Related Area and Label objects, Scene, Script and storage
Dashboard declarations were also tested for read-only adoption and safe CR
deletion, including restart, status reconstruction, conflict and disappearance.
The Floor scan and paused import were tested end-to-end; this does not
establish scanner import for the other kinds.

## Migration waiting-state noise record

- **2026-12-13:** a disposable k3d cluster ran the operator (chart defaults,
  migration disabled) with a `HomeAssistant` target that had no
  `HomeAssistantConfiguration`. During a 10-minute steady window the operator
  emitted **0** repeated `Waiting for HomeAssistantConfiguration` messages and
  performed **0** status writes (the resourceVersion stayed `1009`). The old
  5-second loop would have produced about 120 messages in the same window, so
  the observed reduction was 100%, exceeding the 80% target.
- Restarting the operator during the wait preserved the
  `WaitingForConfiguration` condition. Creating the configuration changed the
  reason to `StatefulSetNotReady`, proving the controller resumes promptly.

## Native backup validation record

- **2026-11-05:** `HA_VERSION=2026.10.4 make test-e2e-backup
  K3D_CLUSTER_E2E=ha-backup-validation-e2e` passed (5 specs, 3m44s). The
  approved native onboarding recovery on a fresh loopback-only Container
  verified the Local To-do config entry, stable entity identity, and control
  item from the private recovery workspace, using a protected original archive
  and retained key. No archive, token, or recovery key was emitted.
- **2026-11-05:** the same backup target passed (5 specs, 3m55s) with
  `includeDatabase` enabled and disabled. Two fresh recovery targets retained
  the Local To-do file and control item; a previously recorded local state was
  present only in the database-enabled recovery. External databases were not
  tested.
- **2026-11-05:** `HA_VERSION=2026.10.4 make test-e2e-critical-a
  K3D_CLUSTER_E2E=ha-backup-validation-e2e` passed (16 specs, 4m05s).
  `make test` and `make docs-verify` also passed; backup destination failure
  across multiple agents was not exercised against real HA.
- **2026-11-05:** a separate, approved manual native onboarding API upload
  and restore on a fresh HA Container 2026.10.4 recovered the Local To-do
  configuration, entity identity, and control item with the retained key.
  The test source had already been cleaned up before this manual restore;
  the automated recovery separately checked the running source. The private
  export and disposable target were removed afterward.

## E2E workflow timing record

Before community repository consolidation, successful CI run
[40181823757](https://github.com/przemekhys/homeassistant-operator/actions/runs/40181823757)
took about 17 min 40 s overall: community-repository A took 11 min 20 s and B
12 min 39 s, including their separate setup and cleanup. The consolidated job
overlaps activation and propagation waits and uses one bootstrap; its timeout
retains headroom until cold-run CI timings establish a new baseline. Timeouts
are failure budgets, not measured durations.
