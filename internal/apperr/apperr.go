// Package apperr 是业务错误和错误码表。
//
// service 发现业务上不允许（密码错、不是你的单、状态不对）就返回这里的错误；
// handler 用 errors.As 认出它，按里面的 HTTP 状态码和 code 回给前端。
// 其他错误（数据库断了、SQL 写错）一律当 500，不把内部细节返回给前端。
package apperr

import "net/http"

// Error 实现了 error 接口（有 Error() string 方法），所以能当 error 一路 return 上去。
type Error struct {
	HTTP int    // HTTP 状态码：401、403、404、409……
	Code int    // 业务错误码：前 3 位是 HTTP 状态码，后 2 位区分具体原因
	Msg  string // 给人看的提示
}

func (e *Error) Error() string { return e.Msg }

func newErr(http, code int, msg string) *Error { return &Error{HTTP: http, Code: code, Msg: msg} }

// 错误码表。code = 0 是成功（见 handler/response.go）。
var (
	ErrBadRequest = newErr(http.StatusBadRequest, 40000, "参数错误")

	ErrUnauthenticated = newErr(http.StatusUnauthorized, 40100, "未登录或登录已失效")
	ErrBadCredentials  = newErr(http.StatusUnauthorized, 40101, "用户名或密码错误")

	ErrForbidden    = newErr(http.StatusForbidden, 40300, "没有权限")
	ErrUserDisabled = newErr(http.StatusForbidden, 40301, "账号已停用")
	ErrNotOwner     = newErr(http.StatusForbidden, 40302, "不是你的单据")
	ErrWrongLevel   = newErr(http.StatusForbidden, 40303, "还没轮到你的审批级别")

	ErrNotFound = newErr(http.StatusNotFound, 40400, "单据不存在")

	// 409：请求本身没错，但和单据当前状态冲突（比如审批一张已经批完的单）
	ErrBadStatus = newErr(http.StatusConflict, 40900, "单据当前状态不允许这个操作")
)

// BadRequest 返回一个带具体原因的 400，比如"数量必须大于 0"。
func BadRequest(msg string) *Error { return newErr(http.StatusBadRequest, 40000, msg) }

// Conflict 返回一个带具体原因的 409，比如"收货数量超过未收数量"。
func Conflict(msg string) *Error { return newErr(http.StatusConflict, 40900, msg) }
