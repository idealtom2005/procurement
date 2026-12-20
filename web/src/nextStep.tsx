// "下一步该谁做什么"：按单据当前的状态和数量算出来，显示在申请详情、订单详情顶部。
// 一条采购要换好几个人接着办，不写出来很容易卡在中间，比如收完货以为财务那里会自动有发票。
import { ArrowRightOutlined, CheckCircleFilled } from '@ant-design/icons'
import { LEVEL_NAME, type PO, type PR } from './types'

type Step = { text: string; mine?: boolean; end?: boolean } // mine：轮到当前登录的人；end：流程走完或终止，不用再做什么

export function NextStep({ step }: { step: Step }) {
  return (
    <div className={'next-step' + (step.mine ? ' mine' : '') + (step.end ? ' end' : '')}>
      {step.end ? <CheckCircleFilled /> : <ArrowRightOutlined />}
      <span><b>{step.end ? '' : step.mine ? '轮到你：' : '下一步：'}</b>{step.text}</span>
    </div>
  )
}

type Me = { id: number; level: number; can: (perm: string) => boolean }

export function prStep(pr: PR, me: Me): Step {
  const own = pr.requester_id === me.id
  switch (pr.status) {
    case 1: return { text: own ? '提交审批' : '等申请人提交审批', mine: own }
    case 2: {
      const level = pr.approvals?.find((a) => a.step_no === pr.current_step)?.required_level ?? 1
      const mine = me.can('pr:approve') && me.level === level
      return { text: mine ? '审批这张申请，通过或驳回' : `等 ${LEVEL_NAME[level]} 审批`, mine }
    }
    case 3: return { text: me.can('po:write') ? '到“待下单”里比价下单' : '等采购员比价下单', mine: me.can('po:write') }
    case 4: return { text: own ? '按审批意见修改，再重新提交' : '等申请人修改后重新提交', mine: own }
    case 5: return { text: '申请已撤回', end: true }
  }
  const items = pr.items ?? []
  if (items.some((it) => it.shipped_qty > it.received_qty)) return { text: own ? '确认收货，在下面按物料收' : '等申请人确认收货', mine: own }
  if (items.some((it) => it.shipped_qty < it.ordered_qty)) return { text: '等供应商发货' }
  const open = (pr.orders ?? []).filter((o) => o.status !== 4 && o.status !== 5).length
  if (open) return { text: `货已收齐，等供应商开发票（还有 ${open} 张订单没开完）。开完票财务才能付款` }
  return { text: '货已收齐、发票已匹配，付款由财务处理', end: true }
}

export function poStep(po: PO, can: (perm: string) => boolean): Step {
  const supplier = can('supplier:order')
  const items = po.items ?? []
  const sum = (f: (it: (typeof items)[number]) => number) => items.reduce((s, it) => s + Math.max(0, f(it)), 0)
  if (po.status === 5) return { text: '订单已取消', end: true }
  if (po.status === 0) return { text: can('po:write') ? '比价下单' : '等采购员比价下单', mine: can('po:write') }
  const diff = (po.invoices ?? []).find((i) => i.match_status === 3)
  if (diff) return { text: `发票 ${diff.invoice_no} 和订单、收货对不上，核对后由财务重新匹配`, mine: can('invoice:pay') }
  const toPay = (po.invoices ?? []).filter((i) => i.match_status === 2 && i.pay_status === 0).length
  if (toPay && can('invoice:pay')) return { text: `${toPay} 张发票匹配通过，可以放款`, mine: true }
  // 同时有几件事能做时，先说当前这个人能做的
  const toShip = sum((it) => it.quantity - it.shipped_qty)
  const toReceive = sum((it) => it.shipped_qty - it.received_qty)
  const toInvoice = sum((it) => it.received_qty - it.invoiced_qty)
  if (supplier && toShip) return { text: `发货，还有 ${toShip} 件没发` + (toInvoice ? `；已收货的 ${toInvoice} 件也可以先开发票` : ''), mine: true }
  if (supplier && toInvoice) return { text: `对方已收货，请开发票（${toInvoice} 件没开）。开完票财务才能付款`, mine: true }
  if (toReceive) return { text: `等申请人确认收货（${toReceive} 件已发未收）` }
  if (toShip) return { text: `等供应商发货（还有 ${toShip} 件）` }
  if (toInvoice) return { text: `货已收齐，等供应商开发票（${toInvoice} 件没开）` }
  if (toPay) return { text: '发票匹配通过，等财务放款' }
  return { text: '已付款，这张订单走完了', end: true }
}
