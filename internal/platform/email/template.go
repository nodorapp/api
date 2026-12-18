package email

// Shared chrome for every transactional email Nodora sends: a branded
// header, a white card, and a footer disclaimer. Every consuming
// module supplies only its own body content — see sessions',
// organizations', and billing's own email_templates.go — so welcome,
// invite, and receipt email all look like the same product instead of
// three one-off fmt.Sprintf strings. The colors mirror
// packages/ui/src/tokens.css's light palette (email clients don't run
// CSS custom properties, so these are the resolved hex values, not
// `var(--color-*)`).
const (
	pageBackground = "#f4f5f7"
	cardBackground = "#ffffff"
	cardBorder     = "#e3e4e8"
	brandColor     = "#2a5fd9"
	textColor      = "#1c1c1e"
	mutedColor     = "#6b6b72"
	emailFontStack = "-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif"
)

// Layout wraps bodyHTML in that shared chrome. preheaderText is the
// one-line summary an inbox list shows next to the subject — hidden
// once the email itself is open.
func Layout(preheaderText, bodyHTML string) string {
	return `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>Nodora</title>
</head>
<body style="margin:0; padding:0; background-color:` + pageBackground + `; font-family:` + emailFontStack + `;">
<span style="display:none; visibility:hidden; opacity:0; height:0; width:0; overflow:hidden; mso-hide:all;">` + preheaderText + `</span>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color:` + pageBackground + `;">
<tr><td align="center" style="padding:32px 16px;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:480px;">
<tr><td style="padding:0 8px 20px;">
<span style="font-size:20px; font-weight:700; color:` + brandColor + `; font-family:` + emailFontStack + `;">Nodora</span>
</td></tr>
<tr><td style="background-color:` + cardBackground + `; border:1px solid ` + cardBorder + `; border-radius:14px; padding:32px; color:` + textColor + `; font-size:15px; line-height:1.6;">
` + bodyHTML + `
</td></tr>
<tr><td style="padding:20px 8px 0;">
<p style="margin:0; font-size:12px; line-height:1.5; color:` + mutedColor + `;">Sent by Nodora. If you weren't expecting this email, you can safely ignore it.</p>
</td></tr>
</table>
</td></tr>
</table>
</body>
</html>`
}

// Button renders a CTA link styled as a solid, legitimately-branded
// button — the thing a plain "click here" link doesn't have, and one
// more small signal that distinguishes a real transactional email from
// a phishing one.
func Button(label, url string) string {
	return `<table role="presentation" cellpadding="0" cellspacing="0" style="margin:24px 0;"><tr><td style="background-color:` + brandColor + `; border-radius:8px;">
<a href="` + url + `" style="display:inline-block; padding:12px 24px; font-size:15px; font-weight:600; color:#ffffff; text-decoration:none; border-radius:8px; font-family:` + emailFontStack + `;">` + label + `</a>
</td></tr></table>`
}

// MutedColor exposes the shared muted-text color for a module's own
// secondary lines (a fallback-link line under a button, a footnote)
// that need to match the layout's palette without duplicating the hex.
const MutedColor = mutedColor
