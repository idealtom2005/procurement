// 后端 JSON 的形状（只写页面用到的字段）和状态的中文名。
export type Role = 'requester' | 'approver' | 'buyer' | 'admin' | 'supplier' | 'finance'
export type User = { id: number; username: string; real_name: string; role: Role; approval_level: number; status: number; supplier_id: number | null; supplier_name?: string }

// ordered/shipped/received：这个物料下单了多少、供应商发了多少、收了多少（各张订单加起来）
export type PRItem = { id: number; material_id: number; material_name: string; quantity: number; est_price: string; amount: string
  ordered_qty: number; shipped_qty: number; received_qty: number }
export type Approval = { id: number; step_no: number; required_level: number; status: number; approver_name: string; comment: string; acted_at: string | null }
export type PR = {
  id: number; pr_no: string; title: string; reason: string; requester_id: number; requester_name: string
  total_amount: string; status: number; current_step: number; created_at: string; items?: PRItem[]; approvals?: Approval[]
  orders?: { id: number; po_no: string; status: number; buyer_name: string; supplier_name?: string }[] // 按供应商拆成的几张订单
}

export type POItem = { id: number; material_id: number; material_name: string; spec: string; unit: string; quantity: number; shipped_qty: number
  unit_price: string; amount: string; price_reason: string; received_qty: number; invoiced_qty: number }
export type Shipment = { id: number; ship_no: string; shipped_at: string; items: { po_item_id: number; quantity: number }[] }
export type Receipt = { id: number; gr_no: string; received_at: string; items: { po_item_id: number; quantity: number }[] }
export type Invoice = { id: number; invoice_no: string; supplier_id: number; po_id: number; total_amount: string; invoice_date: string; match_status: number; match_note: string; created_at: string
  pay_status: number; paid_at: string | null; po_no?: string; supplier_name?: string
  items: { po_item_id: number; quantity: number; unit_price: string; amount: string }[] }
export type PO = {
  id: number; po_no: string; pr_id: number; pr_no: string; pr_title: string; requester_id: number; supplier_id: number; supplier_name: string; buyer_name: string
  total_amount: string; status: number; created_at: string; items?: POItem[]; shipments?: Shipment[]; receipts?: Receipt[]; invoices?: Invoice[]
}
export type Quote = { id: number; supplier_id: number; material_id: number; price: string; status: number; updated_at: string
  material_name?: string; material_spec?: string; material_unit?: string; supplier_name?: string }
// GET /materials/:id/quotes：所有人有均价；采购员、管理员、财务才有各家报价和最低价、历史最低成交价
export type MaterialQuotes = { avg_price: string | null; quote_count: number; quotes?: Quote[]; min_price?: string; hist_min_price?: string }

export type Supplier = { id: number; code: string; name: string; contact_name: string; contact_phone: string; status: number; created_by: number; review_note: string; created_at: string
  created_by_name: string; reviewed_by_name: string }
export type Material = { id: number; code: string; name: string; spec: string; unit: string; category: string; ref_price: string; status: number }

// [文字, antd Tag 颜色]
export const PR_STATUS: Record<number, [string, string]> = {
  1: ['草稿', 'default'], 2: ['审批中', 'processing'], 3: ['已批准', 'success'], 4: ['已驳回', 'error'], 5: ['已撤回', 'default'], 6: ['已下单', 'purple'],
}
export const APPROVAL_STATUS: Record<number, [string, string]> = {
  0: ['未轮到', 'default'], 1: ['待审批', 'processing'], 2: ['通过', 'success'], 3: ['驳回', 'error'], 4: ['已关闭', 'default'],
}
export const PO_STATUS: Record<number, [string, string]> = {
  0: ['待下单', 'warning'], 1: ['已下单', 'processing'], 2: ['部分收货', 'cyan'], 3: ['已收齐', 'blue'], 4: ['已完成', 'success'], 5: ['已取消', 'default'],
}
export const SUPPLIER_STATUS: Record<number, [string, string]> = {
  1: ['待审核', 'warning'], 2: ['启用', 'success'], 3: ['驳回', 'error'], 4: ['停用', 'default'],
}
export const MATCH_STATUS: Record<number, [string, string]> = { 1: ['待匹配', 'default'], 2: ['匹配通过', 'success'], 3: ['有差异', 'error'] }
export const ROLE_NAME: Record<Role, string> = { requester: '申请人', approver: '审批人', buyer: '采购员', admin: '管理员', supplier: '供应商', finance: '财务' }
export const PAY_STATUS: Record<number, [string, string]> = { 0: ['未付款', 'warning'], 1: ['已付款', 'success'] }
export const LEVEL_NAME: Record<number, string> = { 1: '1 级 部门经理', 2: '2 级 财务总监', 3: '3 级 总经理' }

export const fmtTime = (s?: string | null) => (s ? s.replace('T', ' ').slice(0, 16) : '')
export const money = (s?: string) => (s === undefined ? '' : '¥' + Number(s).toLocaleString('zh-CN', { minimumFractionDigits: 2 }))
