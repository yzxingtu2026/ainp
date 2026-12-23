package sandboxexec

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
)

// Bound the advisory preview independently of the full runtime directory.
// JSON-quote each pair and keep whole entries, even with long Unicode titles.
func runGuide(ac *auth.Context, actions action.RunProjection, labels []byte) string {
	const previewBytes = 1024
	var preview strings.Builder
	preview.WriteByte('[')
	for _, item := range actions {
		pair, _ := json.Marshal([2]string{item.ID, item.Title})
		if preview.Len()+len(pair)+2 > previewBytes {
			break
		}
		if preview.Len() > 1 {
			preview.WriteByte(',')
		}
		preview.Write(pair)
	}
	preview.WriteByte(']')
	const key = "runner.run_api_guide"
	guide := i18n.T(ac.Language, key)
	if guide == key {
		// Standalone slots can be used before the Host loads its language assets.
		guide = "AINP_API_BASE_URL={base}. AINP_TOKEN is a trigger-scoped Bearer valid only during this job. Never log it. GET {base}actions, POST {base}actions/<id> JSON, code/message_key/data. navigation.help(menu_id=ai.runners). Actions (%d): %s. Online labels: %s."
	}
	return " " + fmt.Sprintf(guide, len(actions), preview.String(), labels)
}
