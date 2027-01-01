package common

import (
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net/smtp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

func generateMessageID() (string, error) {
	split := strings.Split(SMTPFrom, "@")
	if len(split) < 2 {
		return "", fmt.Errorf("invalid SMTP account")
	}
	domain := strings.Split(SMTPFrom, "@")[1]
	return fmt.Sprintf("<%d.%s@%s>", time.Now().UnixNano(), GetRandomString(12), domain), nil
}

func shouldUseSMTPLoginAuth() bool {
	if SMTPForceAuthLogin {
		return true
	}
	return isOutlookServer(SMTPAccount) || slices.Contains(EmailLoginAuthServerList, SMTPServer)
}

func getSMTPAuth() smtp.Auth {
	return AutoSMTPAuth(SMTPAccount, SMTPToken)
}

func shouldAuthenticateSMTP() bool {
	return SMTPAccount != "" && SMTPToken != ""
}

func smtpTLSConfig() *tls.Config {
	return &tls.Config{
		ServerName:         SMTPServer,
		InsecureSkipVerify: SMTPInsecureSkipVerify, // #nosec G402 -- admin-controlled SMTP compatibility option.
	}
}

func newSMTPClient(addr string) (*smtp.Client, error) {
	if SMTPSSLEnabled || (SMTPPort == 465 && !SMTPStartTLSEnabled) {
		conn, err := tls.Dial("tcp", addr, smtpTLSConfig())
		if err != nil {
			return nil, err
		}
		client, err := smtp.NewClient(conn, SMTPServer)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		return client, nil
	}

	client, err := smtp.Dial(addr)
	if err != nil {
		return nil, err
	}

	if SMTPStartTLSEnabled {
		startTLSSupported, _ := client.Extension("STARTTLS")
		if !startTLSSupported {
			_ = client.Close()
			return nil, fmt.Errorf("SMTP server does not support STARTTLS")
		}
		if err := client.StartTLS(smtpTLSConfig()); err != nil {
			_ = client.Close()
			return nil, err
		}
	}

	return client, nil
}

// emailDeliveryRecorder is set by the model layer at startup. common cannot
// import model without a cycle, so the recorder is injected rather than called
// directly. Every SendEmail caller is covered by the wrapper below, so a new
// call site cannot forget to record.
var emailDeliveryRecorder atomic.Pointer[func(receiver string, purpose string, err error)]

// SetEmailDeliveryRecorder installs the recorder. Safe to call before or after
// mail starts flowing; until it is set, sends simply go unrecorded.
func SetEmailDeliveryRecorder(record func(receiver string, purpose string, err error)) {
	if record == nil {
		emailDeliveryRecorder.Store(nil)
		return
	}
	emailDeliveryRecorder.Store(&record)
}

// SendEmail sends one message and records whether the mail server accepted it.
// Acceptance is not delivery: a message accepted here can still bounce or be
// filed as spam. What is recorded is only what send time can observe.
func SendEmail(subject string, receiver string, content string) error {
	return SendEmailForPurpose("", subject, receiver, content)
}

// SendEmailForPurpose is SendEmail with a label for the recorded attempt, so an
// operator can tell a failed verification code from a failed billing notice.
func SendEmailForPurpose(purpose string, subject string, receiver string, content string) error {
	err := sendEmail(subject, receiver, content)
	if recorder := emailDeliveryRecorder.Load(); recorder != nil {
		(*recorder)(receiver, purpose, err)
	}
	return err
}

func sendEmail(subject string, receiver string, content string) error {
	return sendEmailWithContentType(subject, receiver, "text/html; charset=UTF-8", []byte(content))
}

// sendEmailWithContentType writes one message with the given body, which is
// either a single HTML part (upstream's path) or a multipart/alternative body
// built by BuildMultipartEmail (UNIFYAPI-BRAND: every branded email).
func sendEmailWithContentType(subject string, receiver string, contentType string, body []byte) error {
	return sendEmailWithHeaders(subject, receiver, contentType, body, "")
}

// sendEmailWithHeaders is sendEmailWithContentType plus extra header lines,
// each ending in CRLF (UNIFYAPI-FORK: List-Unsubscribe on the weekly update).
func sendEmailWithHeaders(subject string, receiver string, contentType string, body []byte, extraHeaders string) error {
	if SMTPFrom == "" { // for compatibility
		SMTPFrom = SMTPAccount
	}
	id, err2 := generateMessageID()
	if err2 != nil {
		return err2
	}
	if SMTPServer == "" && SMTPAccount == "" {
		return fmt.Errorf("SMTP server is not configured")
	}
	encodedSubject := fmt.Sprintf("=?UTF-8?B?%s?=", base64.StdEncoding.EncodeToString([]byte(subject)))
	mail := []byte(fmt.Sprintf("To: %s\r\n"+
		"From: %s <%s>\r\n"+
		"Subject: %s\r\n"+
		"Date: %s\r\n"+
		"Message-ID: %s\r\n"+ // 添加 Message-ID 头
		"%s"+
		"MIME-Version: 1.0\r\n"+
		"Content-Type: %s\r\n\r\n%s\r\n",
		receiver, SystemName, SMTPFrom, encodedSubject, time.Now().Format(time.RFC1123Z), id, extraHeaders, contentType, body))
	auth := getSMTPAuth()
	addr := fmt.Sprintf("%s:%d", SMTPServer, SMTPPort)
	to := strings.Split(receiver, ";")
	var err error
	client, err := newSMTPClient(addr)
	if err != nil {
		return err
	}
	defer client.Close()
	if shouldAuthenticateSMTP() {
		if err = client.Auth(auth); err != nil {
			return err
		}
	}
	if err = client.Mail(SMTPFrom); err != nil {
		return err
	}
	for _, receiver := range to {
		if err = client.Rcpt(receiver); err != nil {
			return err
		}
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	_, err = w.Write(mail)
	if err != nil {
		return err
	}
	err = w.Close()
	if err != nil {
		return err
	}
	err = client.Quit()
	if err != nil {
		SysError(fmt.Sprintf("failed to send email to %s: %v", receiver, err))
	}
	return err
}
