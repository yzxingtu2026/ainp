---
menu_id: ai.runners
version: 1.5.0
locale: en
use_cases:
  - Check runner status
  - Revoke a runner credential
  - Discover and call platform actions in a sandbox
  - Workflow script input and output
permission_refs:
  - operations.runner_list
---
# AI runners

## Check runner status

Check the node name, last heartbeat, capacity and protocol version. A missed heartbeat marks the node offline until its next heartbeat. Select a runner name or Details to see its configuration, heartbeat and lifetime statistics. Use Refresh to update the page. With job history access, review the ten latest jobs or filter and page through Job history. Expand a row to inspect the script, raw command and output. Raw text can contain sensitive data. Assistant jobs link to their conversation. Check the actual outcome after a timeout or disconnection. Commands are never retried automatically.

## Revoke a runner credential

An administrator with configuration permission can revoke a key under Credentials. This immediately takes linked nodes offline. A forcibly disabled node needs a new credential.

## Discover and call platform actions in a sandbox

Run these commands only inside a claimed job. Discover the available actions first, then use the returned `id` and `input_schema` to construct a JSON body. Only run the second example if the directory includes `workflow.list`. Disable tracing and pass the header to curl on stdin to keep the credential out of arguments and logs.

```sh
set +x
run_api() {
  printf 'Authorization: Bearer %s\n' "$AINP_TOKEN" |
    curl -sS --max-time 10 --header @- "$@"
}
run_api "${AINP_API_BASE_URL}actions?page=1&page_size=20"
run_api -H 'Content-Type: application/json' -d '{"page":1,"page_size":20}' \
  "${AINP_API_BASE_URL}actions/workflow.list"
```

`AINP_API_BASE_URL` ends in `/api/run/v1/`. The GET directory returns `data.items` sorted by action ID, with title, description, permission code, risk, side effect and input schema. Pages start at 1 and default to 20 items, with a maximum of 100. Increment the page while `page × page_size < total`. For POST requests, use the pagination fields in the action's own schema.

Check `code`, `message_key` and `data` in every response. Keep the `request_id` for support.

| HTTP | code | Next step |
| --- | --- | --- |
| 200 | 0 | Read data |
| 200 or 400 | 10001 | Correct the fields using the input schema |
| 401 | 10002 | Stop calling the API. The credential, lease or job is no longer valid. |
| 403 | 10003 | Check the triggering user's current permissions and authorization version. Never borrow credentials. |

Manual jobs use the triggering user's permissions. The workflow owner triggers unattended runs. The directory covers every read and write action the trigger may currently use, including mutations and high-risk actions; calls need no per-action confirmation because the token is the authorization. Only actions requiring a live human interaction are excluded. Resources created by writes (attachments, knowledge bases, etc.) belong to the triggering account and are interchangeable with the session. Writes take real effect, so verify business intent before calling. Stop on lease expiry, deadline or job termination. The token expires with the job. Never print, log, save or share it in a conversation or tool result. Send it only to the injected API base. Keep shell tracing and verbose curl logs disabled.

## Workflow script input and output

Python: from ainp_io import arguments, input, emit. Node: const { arguments: args, input, emit } = require('ainp_io'). arguments and input alias the object parsed from AINP_INPUT_JSON. Use ${$input/a} or ${$nodes/id/b} in arguments, alone or in text. Same-key mapping wins. Call emit(obj) once for JSON stdout (8 KiB receipt). Optional object output_schema is enforced by the platform. Bind $nodes/id/field directly.
