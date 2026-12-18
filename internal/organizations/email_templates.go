package organizations

import (
	"fmt"
	"html"

	"github.com/nodorapp/api/internal/platform/email"
)

func inviteEmailSubject(organizationName string) string {
	return fmt.Sprintf("You've been invited to join %s on Nodora", organizationName)
}

func inviteEmailHTML(organizationName, acceptURL string) string {
	// organizationName is a user-chosen org name, so it's escaped before
	// going into the HTML body, unlike acceptURL (an href value, not
	// rendered text, and already a token this service generated itself).
	escapedName := html.EscapeString(organizationName)
	body := `<p style="margin:0 0 16px;">You've been invited to join <strong>` + escapedName + `</strong> on Nodora.</p>
<p style="margin:0 0 4px;">Accept the invitation to get started:</p>` +
		email.Button("Accept invitation", acceptURL) +
		`<p style="margin:16px 0 0; font-size:13px; color:` + email.MutedColor + `;">Or paste this link into your browser:<br><span style="word-break:break-all;">` + acceptURL + `</span></p>`
	return email.Layout("You've been invited to join "+escapedName+" on Nodora.", body)
}

func inviteEmailText(organizationName, acceptURL string) string {
	return fmt.Sprintf("You've been invited to join %s on Nodora.\n\nAccept the invitation: %s", organizationName, acceptURL)
}
