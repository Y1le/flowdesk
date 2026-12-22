<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { projectApi, state, t } from './client.js'

const info = ref(null)
const tab = ref('ledger')
const ledger = ref([])
const orders = ref([])
const products = ref([])
const cursors = ref({ ledger: '', orders: '' })
const loading = ref(false)
const failed = ref(false)
const paymentError = ref(false)
const purchasing = ref(false)
const selectedProduct = ref(null)
const isLedger = computed(() => tab.value === 'ledger')
const rows = computed(() => isLedger.value ? ledger.value : orders.value)
const locale = computed(() => state.lang === 'zh' ? 'zh-CN' : 'en-US')
const clock = computed(() => new Intl.DateTimeFormat(locale.value, {
  timeZone: state.project.timezone, year: 'numeric', month: '2-digit', day: '2-digit',
  hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23',
}))
const number = v => v.toLocaleString(locale.value)
const signed = v => (v > 0 ? '+' : '') + number(v)
function price(item) {
  const fmt = new Intl.NumberFormat(locale.value, { style: 'currency', currency: item.currency, currencyDisplay: 'code' })
  return fmt.format(item.amount_minor / 10 ** fmt.resolvedOptions().maximumFractionDigits)
}
function label(kind) {
  return {
    purchase: t('购买到账', 'Purchase'),
    refund: t('退款冲正', 'Refund'),
    hold: t('预占', 'Hold'),
    release: t('释放预占', 'Release'),
    settle: t('用量结算', 'Settlement'),
    paid: t('已付款', 'Paid'),
    pending: t('待确认', 'Pending'),
    refunded: t('已退款', 'Refunded'),
  }[kind] || kind
}

let sequence = 0
let active = true
onBeforeUnmount(() => { active = false; sequence++ })
async function load(more = false) {
  const n = ++sequence
  const key = tab.value
  const cursor = more ? cursors.value[key] : ''
  failed.value = false
  loading.value = true
  try {
    const summary = await projectApi('/billing')
    if (n !== sequence) return
    info.value = summary
    if (!summary.can_manage) {
      ledger.value = []
      orders.value = []
      products.value = []
      return
    }
    const history = await projectApi('/billing/' + key + (cursor ? '?before=' + cursor : ''))
    if (n !== sequence) return
    const target = key === 'ledger' ? ledger : orders
    target.value = more ? target.value.concat(history.items) : history.items
    cursors.value[key] = history.next
    if (summary.payments_enabled && !more) {
      const catalog = await projectApi('/billing/catalog')
      if (n === sequence) products.value = catalog
    }
  } catch {
    if (n !== sequence) return
    failed.value = true
    info.value = null
    products.value = []
    selectedProduct.value = null
  } finally {
    if (n === sequence) loading.value = false
  }
}
watch(tab, () => load(), { immediate: true })
watch(() => state.version, () => {
  // Keep an expanded history stable during unrelated chat updates.
  if (!loading.value && rows.value.length <= 25) load()
})

async function checkout() {
  const item = selectedProduct.value
  if (purchasing.value || !item) return
  const key = ['credit-order', state.project.id, state.user.id, item.product_id].join(':')
  purchasing.value = true
  paymentError.value = false
  try {
    const request = sessionStorage.getItem(key) || crypto.randomUUID()
    sessionStorage.setItem(key, request)
    const data = await projectApi('/billing/orders', 'POST', { product_id: item.product_id, request_id: request })
    if (!active) return
    if (data.checkout_url) {
      const target = new URL(data.checkout_url)
      if (target.protocol !== 'https:') throw new Error()
      window.location.assign(target.href)
    } else {
      sessionStorage.removeItem(key)
      selectedProduct.value = null
      await load()
    }
  } catch {
    paymentError.value = true
  } finally {
    purchasing.value = false
  }
}
</script>

<template>
  <section class="billing">
    <header class="heading">
      <div>
        <h2>{{ t('项目积分', 'Project credits') }}</h2>
        <span class="muted">{{ state.project.name }} · {{ state.project.timezone }}</span>
      </div>
      <button type="button" class="btn" :disabled="loading" @click="load()">
        <i class="ri-refresh-line"></i> {{ t('刷新', 'Refresh') }}
      </button>
    </header>
    <div v-if="failed" class="notice" role="alert">
      <i class="ri-error-warning-line"></i>
      {{ t('无法读取当前项目的账单，请检查访问权限并刷新。', 'Could not load this project. Check access and refresh.') }}
    </div>
    <div v-else-if="!info" class="empty" role="status">{{ t('正在读取积分…', 'Loading credits…') }}</div>
    <template v-else>
      <section class="stats">
        <div class="wallet">
          <div><i class="ri-coins-line"></i> {{ t('可用积分', 'Available credits') }}</div>
          <strong>{{ number(info.balance) }}</strong>
          <span>{{ t('预占中', 'On hold') }} &nbsp;{{ number(info.held) }}</span>
        </div>
        <div class="terms">
          <div class="term-title">
            <i class="ri-checkbox-circle-fill"></i>
            {{ t('基础功能永久免费', 'Free core features') }}
          </div>
          <p>{{ t('本项目独立计费。只有使用计费功能才会消耗积分，其他项目无法使用这里的余额。', 'Credits cover metered features only. Your balance stays with this project.') }}</p>
          <div v-if="!info.payments_enabled" class="notice">
            <i class="ri-information-line"></i>
            {{ t('支付服务尚未接入，暂不可购买积分。', 'Credit purchases are unavailable until a payment provider is connected.') }}
          </div>
          <template v-else-if="info.can_manage">
            <div v-if="!products.length" class="notice">{{ t('暂无可购买的积分。', 'No credits available for purchase.') }}</div>
            <div class="choices">
              <button v-for="item in products" :key="item.product_id" class="btn" @click="selectedProduct = item; paymentError = false">
                {{ number(item.credits) }} {{ t('积分', 'credits') }} · {{ price(item) }}
              </button>
            </div>
            <div v-if="selectedProduct" class="confirmation">
              <p>{{ t('为以下项目购买积分', 'Buy credits for') }} <b>{{ state.project.name }}</b> · {{ number(selectedProduct.credits) }} {{ t('积分', 'credits') }} · {{ price(selectedProduct) }}</p>
              <button type="button" class="btn" :disabled="purchasing" @click="selectedProduct = null">{{ t('取消', 'Cancel') }}</button>
              <button type="button" class="btn primary" :disabled="purchasing" @click="checkout">{{ t('前往支付', 'Continue to checkout') }}</button>
              <p v-if="paymentError" role="alert">{{ t('无法打开支付页面，请核对订单并重试。', 'Checkout unavailable. Check your order and retry.') }}</p>
            </div>
          </template>
        </div>
      </section>
      <section v-if="info.can_manage" class="history">
        <div class="tabs">
          <button type="button" :aria-pressed="isLedger" @click="tab = 'ledger'">{{ t('积分明细', 'Credit activity') }}</button>
          <button type="button" :aria-pressed="!isLedger" @click="tab = 'orders'">{{ t('购买订单', 'Orders') }}</button>
        </div>
        <div v-if="isLedger" class="table-wrap">
          <table>
            <thead><tr>
              <th>{{ t('时间', 'Time') }}</th><th>{{ t('类型', 'Type') }}</th>
              <th>{{ t('关联编号', 'Reference') }}</th>
              <th class="amount">{{ t('可用变化', 'Available change') }}</th>
              <th class="amount">{{ t('预占变化', 'Held change') }}</th>
              <th class="amount">{{ t('可用余额', 'Balance') }}</th>
            </tr></thead>
            <tbody>
              <tr v-for="row in ledger" :key="row.kind + ':' + row.ref">
                <td>{{ clock.format(new Date(row.created_at)) }}</td>
                <td>
                  {{ label(row.kind) }}
                  <small v-if="row.kind === 'settle'">{{ t('消耗', 'Used') }} {{ number(-row.delta - row.held_delta) }}</small>
                </td>
                <td>{{ row.ref }}<small v-if="row.feature">{{ row.feature }} · {{ row.rate_version }}</small></td>
                <td class="amount" :class="{gain:row.delta>0}">{{ signed(row.delta) }}</td>
                <td class="amount">{{ signed(row.held_delta) }}</td>
                <td class="amount">{{ number(row.balance) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-else class="table-wrap">
          <table>
            <thead><tr>
              <th>{{ t('创建时间', 'Created') }}</th><th>{{ t('订单号', 'Order ID') }}</th>
              <th>{{ t('状态', 'Status') }}</th><th class="amount">{{ t('积分', 'Credits') }}</th>
              <th class="amount">{{ t('订单金额', 'Amount') }}</th>
            </tr></thead>
            <tbody>
              <tr v-for="order in orders" :key="order.id">
                <td>{{ clock.format(new Date(order.created_at)) }}</td><td>{{ order.id }}</td>
                <td>{{ label(order.state) }}</td><td class="amount">{{ number(order.credits) }}</td>
                <td class="amount">{{ price(order) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-if="!rows.length" class="empty" role="status">
          <i :class="isLedger ? 'ri-file-list-3-line' : 'ri-bill-line'"></i>
          {{ loading ? t('正在读取…', 'Loading…') : isLedger ? t('暂无积分变动', 'No credit activity yet') : t('暂无购买订单', 'No purchases yet') }}
        </div>
        <button v-else-if="cursors[tab]" type="button" class="btn more" :disabled="loading" @click="load(true)">{{ t('加载更多', 'Load more') }}</button>
      </section>
      <div v-else class="notice"><i class="ri-lock-line"></i>{{ t('仅项目所有者可以查看订单和积分明细。', 'Only the project owner can view orders and activity.') }}</div>
    </template>
  </section>
</template>

<style scoped>
.billing{height:100%;min-width:0;background:#f3f6fb;border-radius:14px;padding:22px 24px;overflow:auto;font-size:14px;color:#1e293b;line-height:1.55}
.heading,.tabs,.notice,.choices,.term-title,.wallet>div,.btn{display:flex;align-items:center;gap:8px}
.heading{justify-content:space-between;margin-bottom:18px}
.heading>div,.terms{min-width:0;overflow-wrap:anywhere}
.heading .btn{flex:none}
h2{font-size:20px;line-height:1.4;margin:0 0 4px}
.muted,small,.notice,.empty{font-size:13px}
.stats{display:grid;grid-template-columns:minmax(230px,.85fr) minmax(0,1.7fr);gap:16px;margin-bottom:18px}
.wallet,.terms,.history{border-radius:14px;border:1px solid #e6ebf3;background:#fff}
.wallet,.terms{display:flex;flex-direction:column;justify-content:center;align-items:flex-start;padding:20px 24px}
.wallet{color:white;background:radial-gradient(ellipse at 96% 105%, #72bfff88, transparent 65%),linear-gradient(120deg,#225adc,#347ef2);border-color:transparent}
.wallet i{font-size:19px}
.wallet strong{font-size:clamp(24px,2.5vw,38px);font-variant-numeric:tabular-nums;line-height:1.4;margin:7px 0;overflow-wrap:anywhere;max-width:100%}
.wallet span{color:#f0f7ff;font-size:13px}
.term-title{font-weight:600;font-size:16px}
.term-title i,.gain{color:#138864}
p{color:#64748b;margin:6px 0 12px;font-size:13px}
.notice{background:#eff6ff;color:#285bb4;border-radius:8px;padding:8px 12px}
.notice i{font-size:17px}
.choices,.confirmation{display:flex;gap:8px;flex-wrap:wrap}
.confirmation{margin-top:10px}.confirmation p{width:100%}
.history{padding:0 18px 18px;min-height:250px}
.tabs{border-bottom:1px solid #e7ecf2;gap:24px;margin-bottom:14px}
.tabs button{background:transparent;color:#64748b;padding:15px 0 13px;border:none;border-bottom:2px solid transparent;font:inherit;font-weight:500;cursor:pointer}
.tabs button[aria-pressed=true]{color:#2563eb;border-color:#2563eb}
.table-wrap{overflow:auto}
table{width:100%;min-width:700px;border-spacing:0;text-align:left;font-variant-numeric:tabular-nums;font-size:13px}
th,td{padding:11px 13px;border-bottom:1px solid #eef1f6;white-space:nowrap}
th{background:#f8fafc;color:#526175;font-weight:500}
th:first-child{border-radius:8px 0 0 0}th:last-child{border-radius:0 8px 0 0}
td small{display:block;color:#64748b}
.amount{text-align:right}
.empty{display:grid;justify-items:center;color:#64748b;padding:48px 8px;gap:6px}
.empty i{font-size:34px;line-height:1.4;color:#b7c4d6}
.more{margin:16px auto 0}
@media(max-width:880px){
.billing{padding:16px 12px}.stats{grid-template-columns:1fr;gap:12px}
.wallet,.terms{padding:15px 17px}.history{padding:0 12px 14px}.heading{margin-bottom:14px}
}
</style>
