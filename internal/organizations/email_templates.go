package organizations

import "fmt"

func inviteEmailSubject(organizationName string) string {
	return fmt.Sprintf("You've been invited to join %s on Nodora", organizationName)
}

func inviteEmailHTML(organizationName, acceptURL string) string {
	return fmt.Sprintf(
		`<p>You've been invited to join <strong>%s</strong> on Nodora.</p><p><a href="%s">Accept the invitation</a></p>`,
		organizationName, acceptURL,
	)
}

func inviteEmailText(organizationName, acceptURL string) string {
	return fmt.Sprintf("You've been invited to join %s on Nodora.\n\nAccept the invitation: %s", organizationName, acceptURL)
}
