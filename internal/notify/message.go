// Package notify sends task-due digests and event reminder emails over SMTP.
package notify

import "context"

type Message struct {
	To      []string
	Subject string
	Body    string
}

type Sender interface {
	Send(ctx context.Context, m Message) error
}
