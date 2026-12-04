package domain_auth

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"html/template"
	"mime"
	"mime/quotedprintable"
	"net/smtp"
	"path/filepath"

	"ExpenseTracker-Backend/internal/config"
)

type EmailSender struct {
	Config *config.Config
}

func NewEmailSender(cfg *config.Config) *EmailSender {
	return &EmailSender{Config: cfg}
}

func (s *EmailSender) SendTemplateEmail(to string, subject string, templateName string, data interface{}) error {
	// Parse HTML template
	templatePath := filepath.Join("internal", "utils", "templates", templateName)
	tmpl, err := template.ParseFiles(templatePath)
	if err != nil {
		return fmt.Errorf("could not parse template: %w", err)
	}

	var body bytes.Buffer
	mimeHeaders := "MIME-version: 1.0;\nContent-Type: text/html; charset=\"UTF-8\";\n\n"
	body.Write([]byte(fmt.Sprintf("Subject: %s\n%s\n\n", subject, mimeHeaders)))

	err = tmpl.Execute(&body, data)
	if err != nil {
		return fmt.Errorf("could not execute template: %w", err)
	}

	return s.send(to, body.Bytes())
}

// send delivers a raw RFC 822 message over SMTP.
func (s *EmailSender) send(to string, msg []byte) error {
	body := bytes.NewBuffer(msg)
	// Setup Authentication
	auth := smtp.PlainAuth("", s.Config.SMTPUser, s.Config.SMTPPassword, s.Config.SMTPHost)

	// Send Email
	addr := fmt.Sprintf("%s:%s", s.Config.SMTPHost, s.Config.SMTPPort)

	if s.Config.SMTPPort == "465" {
		// Implicit TLS for port 465
		tlsConfig := &tls.Config{
			InsecureSkipVerify: false,
			ServerName:         s.Config.SMTPHost,
		}

		conn, err := tls.Dial("tcp", addr, tlsConfig)
		if err != nil {
			return fmt.Errorf("could not dial TLS: %w", err)
		}
		defer conn.Close()

		client, err := smtp.NewClient(conn, s.Config.SMTPHost)
		if err != nil {
			return fmt.Errorf("could not create SMTP client: %w", err)
		}
		defer client.Close()

		if err = client.Auth(auth); err != nil {
			return fmt.Errorf("could not authenticate SMTP client: %w", err)
		}

		if err = client.Mail(s.Config.SMTPFrom); err != nil {
			return fmt.Errorf("could not set SMTP sender: %w", err)
		}

		if err = client.Rcpt(to); err != nil {
			return fmt.Errorf("could not set SMTP recipient: %w", err)
		}

		w, err := client.Data()
		if err != nil {
			return fmt.Errorf("could not open SMTP data writer: %w", err)
		}
		_, err = w.Write(body.Bytes())
		if err != nil {
			return fmt.Errorf("could not write SMTP data: %w", err)
		}
		err = w.Close()
		if err != nil {
			return fmt.Errorf("could not close SMTP data writer: %w", err)
		}

		_ = client.Quit()
	} else {
		// STARTTLS or plaintext for other ports (e.g. 587)
		err := smtp.SendMail(addr, auth, s.Config.SMTPFrom, []string{to}, body.Bytes())
		if err != nil {
			return fmt.Errorf("could not send email: %w", err)
		}
	}

	return nil
}

// htmlMessage builds a 7-bit-safe RFC 822 message: the SMTP relay (Zoho) advertises neither 8BITMIME
// nor SMTPUTF8, so the body is quoted-printable and a non-ASCII subject is RFC 2047 encoded. Emoji
// and ₹ in the HTML then survive any relay, and mail clients decode them transparently.
func htmlMessage(subject, html string) []byte {
	var msg bytes.Buffer
	msg.WriteString("Subject: " + mime.QEncoding.Encode("UTF-8", subject) + "\r\n")
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/html; charset=\"UTF-8\"\r\n")
	msg.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
	qp := quotedprintable.NewWriter(&msg)
	qp.Write([]byte(html))
	qp.Close()
	return msg.Bytes()
}

// SendHTML sends an already-rendered HTML body.
func (s *EmailSender) SendHTML(to, subject, html string) error {
	return s.send(to, htmlMessage(subject, html))
}

func (s *EmailSender) SendVerificationEmail(to, token string) error {
    data := struct {
        Token string
    }{
        Token: token,
    }
    return s.SendTemplateEmail(to, "Verify your email", "verify_email.html", data)
}

func (s *EmailSender) SendPasswordResetEmail(to, otp string) error {
    data := struct {
        OTP string
    }{
        OTP: otp,
    }
    return s.SendTemplateEmail(to, "Password Reset OTP", "reset_password.html", data)
}