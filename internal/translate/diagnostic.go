package translate

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/tamuto/YakuRelay/internal/auth"
)

type httpStatus int

func (s httpStatus) Error() string { return fmt.Sprintf("HTTP %d", s) }

type stageError struct {
	stage string
	cause error
}

func (e stageError) Error() string { return "【" + e.stage + "】" + Diagnostic(e.cause) }
func (e stageError) Unwrap() error { return e.cause }

// Never display raw transport errors, file paths, or API response bodies.
func Diagnostic(err error) string {
	var stage stageError
	var status httpStatus
	switch {
	case errors.As(err, &stage):
		return stage.Error()
	case IsTimeout(err):
		return "タイムアウトしました"
	case errors.Is(err, auth.ErrLogin):
		return auth.ErrLogin.Error()
	case errors.Is(err, ErrLimited):
		return ErrLimited.Error()
	case errors.Is(err, ErrUnavailable):
		return ErrUnavailable.Error()
	case errors.As(err, &status):
		return status.Error() + " が返されました"
	case errors.Is(err, incomplete):
		return "完全な訳文を受信できませんでした"
	case errors.Is(err, network):
		return "API に接続できませんでした"
	default:
		return "処理に失敗しました。通信、利用制限、モデル設定、保存先を確認してください。"
	}
}

func IsTimeout(err error) bool {
	var timeout net.Error
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout())
}
