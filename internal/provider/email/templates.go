package email

import (
	"fmt"
	"html"
)

func layout(title, intro, ctaLabel, ctaURL, footnote string) (text, htmlBody string) {
	cta := ""
	if ctaLabel != "" && ctaURL != "" {
		cta = "\n\n" + ctaLabel + ": " + ctaURL + "\n"
	}
	text = fmt.Sprintf("%s\n\n%s%s\n\n— The PaySplit Team\n%s\n", title, intro, cta, footnote)
	button := ""
	if ctaLabel != "" && ctaURL != "" {
		button = fmt.Sprintf(`<p style="margin:28px 0"><a href="%s" style="background:#0f766e;color:#fff;padding:12px 20px;border-radius:8px;text-decoration:none;font-weight:600">%s</a></p>`,
			html.EscapeString(ctaURL), html.EscapeString(ctaLabel))
	}
	htmlBody = fmt.Sprintf(`<!doctype html><html><body style="margin:0;background:#f6f7f9;font-family:-apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#111827">
<div style="max-width:560px;margin:0 auto;padding:32px 20px">
<div style="background:#fff;border-radius:12px;padding:32px;border:1px solid #e5e7eb">
<h1 style="font-size:20px;margin:0 0 16px">%s</h1>
<p style="font-size:15px;line-height:1.6;margin:0 0 12px">%s</p>
%s
<p style="font-size:13px;color:#6b7280;line-height:1.6;margin:24px 0 0">%s</p>
</div>
<p style="font-size:12px;color:#9ca3af;text-align:center;margin-top:16px">PaySplit · Salary, automatically split.</p>
</div></body></html>`, html.EscapeString(title), html.EscapeString(intro), button, html.EscapeString(footnote))
	return text, htmlBody
}

func VerificationMessage(firstName, link string) Message {
	name := firstName
	if name == "" {
		name = "there"
	}
	text, htmlBody := layout(
		"Verify your email",
		fmt.Sprintf("Hi %s, confirm your email address to activate your PaySplit account. This link expires in 24 hours.", name),
		"Verify email", link,
		"If you did not create a PaySplit account, you can ignore this message.",
	)
	return Message{Subject: "Verify your PaySplit email", Text: text, HTML: htmlBody}
}

func PasswordResetMessage(firstName, link string) Message {
	name := firstName
	if name == "" {
		name = "there"
	}
	text, htmlBody := layout(
		"Reset your password",
		fmt.Sprintf("Hi %s, we received a request to reset your PaySplit password. This link expires in 60 minutes.", name),
		"Choose a new password", link,
		"If you did not request this, no action is needed and your password will not change.",
	)
	return Message{Subject: "Reset your PaySplit password", Text: text, HTML: htmlBody}
}

func NoticeMessage(title, body string) Message {
	text, htmlBody := layout(title, body, "", "", "You are receiving this because of activity on your PaySplit account.")
	return Message{Subject: title, Text: text, HTML: htmlBody}
}
