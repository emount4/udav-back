package websocket

import (
	"context"
	"net/http"
)

type Socket interface {
	Read(context.Context) ([]byte, error)
	Write(context.Context, []byte) error
	Ping(context.Context) error
	Close() error
}

type Upgrader interface {
	// Accept сам отправляет HTTP-ответ, если обновление соединения отклонено.
	Accept(http.ResponseWriter, *http.Request) (Socket, error)
}
