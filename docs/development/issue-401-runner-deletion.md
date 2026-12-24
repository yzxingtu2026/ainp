# Runner deletion and retained job history

`operations.runner_delete` removes only an offline runner with no queued or running jobs. Its credential is revoked in the same transaction, its runner row is deleted, and all sandbox job rows and events remain available through the runner job list. Historical job `runner_id` values are intentionally no longer foreign-key constrained to a current runner; migration 0117 removes that reference so deletion cannot erase or strand audit history. Reversing 0117 installs the reference as `NOT VALID`: existing history remains readable while later writes are checked.

The delete Action takes the runner ID, requires the normal `operations.runner_delete` permission, and emits an audited high-risk destructive Action. Online runners are rejected so an operator must use force-offline first. Jobs are checked in the deletion transaction. Job creation locks and rechecks the runner in its insert transaction, while Declare and heartbeat serialize through the credential row, preventing a stale process from reviving a deleted runner.

The runners list uses the shared table action factory. Online deletion stays visible but disabled with an explanation. Confirmation explains credential revocation, retained job history, and the impact on workflows pinned by runner name.
