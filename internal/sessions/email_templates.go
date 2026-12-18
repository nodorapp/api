package sessions

import (
	"html"

	"github.com/nodorapp/api/internal/platform/email"
)

const welcomeEmailSubject = "Welcome to Nodora"

func welcomeEmailHTML(displayName, webBaseURL string) string {
	// displayName comes straight from the signed-in Google account
	// (identity.Name), so it's escaped before going into the HTML body —
	// the same reason any other free-text field would be.
	body := `<p style="margin:0 0 16px;">Hi ` + html.EscapeString(displayName) + `,</p>
<p style="margin:0 0 16px;">Welcome to Nodora — your account and first organization are ready to go.</p>
<p style="margin:0 0 4px;">You can sign in any time with the same Google account you just used.</p>` +
		email.Button("Open Nodora", webBaseURL)
	return email.Layout("Your Nodora account is ready.", body)
}

func welcomeEmailText(displayName, webBaseURL string) string {
	return "Hi " + displayName + ",\n\n" +
		"Welcome to Nodora — your account and first organization are ready to go.\n" +
		"You can sign in any time with the same Google account you just used.\n\n" +
		webBaseURL
}
