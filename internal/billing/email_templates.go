package billing

import (
	"fmt"

	"github.com/nodorapp/api/internal/platform/email"
)

func formatCents(amountCents int64) string {
	return fmt.Sprintf("$%.2f", float64(amountCents)/100)
}

func purchaseReceiptEmailSubject() string {
	return "Your Nodora receipt"
}

func purchaseReceiptEmailHTML(amountCents int64, billingURL string) string {
	amount := formatCents(amountCents)
	body := `<p style="margin:0 0 4px;">Thanks for your purchase.</p>
<p style="margin:4px 0 0; font-size:28px; font-weight:700;">` + amount + `</p>
<p style="margin:4px 0 20px; font-size:13px; color:` + email.MutedColor + `;">was charged to your payment method on file.</p>` +
		email.Button("View billing", billingURL)
	return email.Layout("Receipt: "+amount+" charged to your payment method.", body)
}

func purchaseReceiptEmailText(amountCents int64, billingURL string) string {
	return fmt.Sprintf("Thanks for your purchase — %s was charged to your payment method on file.\n\n%s", formatCents(amountCents), billingURL)
}
