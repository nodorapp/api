package billing

import "fmt"

func formatCents(amountCents int64) string {
	return fmt.Sprintf("$%.2f", float64(amountCents)/100)
}

func purchaseReceiptEmailSubject() string {
	return "Your Nodora receipt"
}

func purchaseReceiptEmailHTML(amountCents int64) string {
	return fmt.Sprintf(`<p>Thanks for your purchase — %s was charged to your payment method on file.</p>`, formatCents(amountCents))
}

func purchaseReceiptEmailText(amountCents int64) string {
	return fmt.Sprintf("Thanks for your purchase — %s was charged to your payment method on file.", formatCents(amountCents))
}
