// Package apperr 是业务错误和错误码表。
//
// service 发现业务上不允许（密码错、没轮到你的级别、状态不对）就返回这里的错误；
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
	ErrWrongLevel   = newErr(http.StatusForbidden, 40303, "还没轮到你的审批级别")

	// 不存在和"不是你的、你看不到"都返回它（4-2）：403 会告诉对方这个 id 存在，可以拿来遍历
	ErrNotFound = newErr(http.StatusNotFound, 40400, "单据不存在")

	// 409：请求本身没错，但和单据当前状态冲突（比如审批一张已经批完的单）
	ErrBadStatus = newErr(http.StatusConflict, 40900, "单据当前状态不允许这个操作")
	// 乐观锁没抢到（4-3）：读的时候还能操作，写的时候发现 version 变了，被别人先处理了
	ErrConcurrent = newErr(http.StatusConflict, 40901, "单据刚被别人处理过，请刷新后重试")
	// 同一个 Idempotency-Key 的请求还在处理中（连点、网络重试），见 middleware.Idempotent
	ErrInProgress = newErr(http.StatusConflict, 40902, "同一个操作正在处理，请不要重复提交")

	// 500：不认识的错误和 panic。原因只写日志，前端只看到这句和 request_id
	ErrInternal = newErr(http.StatusInternalServerError, 50000, "服务器内部错误")
)

// Body 是错误响应体 {code, msg, request_id}。handler 和中间件都用它，保证格式一致；
// request_id 让前端报错时能把它带上，后端拿它搜日志。
func Body(e *Error, requestID string) map[string]any {
	return map[string]any{"code": e.Code, "msg": e.Msg, "request_id": requestID}
}

// BadRequest 返回一个带具体原因的 400，比如"数量必须大于 0"。
func BadRequest(msg string) *Error { return newErr(http.StatusBadRequest, 40000, msg) }

// NotFound 返回一个带具体说明的 404，比如"供应商不存在"。
func NotFound(msg string) *Error { return newErr(http.StatusNotFound, 40400, msg) }

// Forbidden 返回一个带具体原因的 403，比如"审核人不能是引入人"。
func Forbidden(msg string) *Error { return newErr(http.StatusForbidden, 40302, msg) }

// Unavailable 返回一个 503：功能暂时不能用，比如"助手没有配置大模型 key"（6-2）。
func Unavailable(msg string) *Error { return newErr(http.StatusServiceUnavailable, 50300, msg) }

// Conflict 返回一个带具体原因的 409，比如"收货数量超过未收数量"。
func Conflict(msg string) *Error { return newErr(http.StatusConflict, 40900, msg) }
