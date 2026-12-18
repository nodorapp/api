package sessions

import "fmt"

const welcomeEmailSubject = "Welcome to Nodora"

func welcomeEmailHTML(displayName string) string {
	return fmt.Sprintf(`<p>Hi %s,</p><p>Welcome to Nodora — your account and first organization are ready to go.</p>`, displayName)
}

func welcomeEmailText(displayName string) string {
	return fmt.Sprintf("Hi %s,\n\nWelcome to Nodora — your account and first organization are ready to go.", displayName)
}
