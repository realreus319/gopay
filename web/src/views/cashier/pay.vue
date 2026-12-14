<template>
  <div class="min-h-screen bg-gradient-to-b from-slate-50 to-slate-100 px-4 py-6">
    <div class="mx-auto w-full max-w-md">
      <!-- 顶部品牌 -->
      <div class="flex items-center gap-2 mb-4 px-1">
        <div class="w-8 h-8 rounded-lg bg-[#07C160] flex items-center justify-center text-white text-lg font-bold">￥</div>
        <div class="text-slate-500 text-sm">安全支付</div>
      </div>

      <!-- 订单卡片 -->
      <div class="bg-white rounded-2xl shadow-sm p-5">
        <div class="text-center">
          <div class="text-slate-500 text-sm">{{ merchant }}</div>
          <div class="mt-2 text-3xl font-bold text-slate-900">
            <span class="text-lg align-top">¥</span>{{ moneyText }}
          </div>
          <div class="mt-2 text-slate-700 font-medium">{{ name }}</div>
          <div class="mt-1 text-xs text-slate-400 font-mono break-all">订单号 {{ outTradeNo }}</div>
        </div>

        <!-- 已支付 -->
        <div v-if="paid" class="mt-6 text-center">
          <div class="text-5xl">✅</div>
          <div class="mt-3 text-lg font-semibold text-green-600">支付成功</div>
          <button
            class="mt-5 w-full py-3 rounded-xl bg-[#07C160] text-white font-medium"
            @click="goBack"
          >返回商户</button>
        </div>

        <!-- 支付中 -->
        <template v-else>
          <!-- 二维码 -->
          <div v-if="qrImage" class="mt-6 text-center">
            <img :src="qrImage" alt="支付二维码" class="mx-auto w-56 h-56 border rounded-xl p-2 bg-white" />
            <div class="mt-2 text-sm text-slate-500">请使用微信扫一扫完成支付</div>
          </div>

          <!-- 按钮区 -->
          <div v-else class="mt-6 space-y-3">
            <button
              v-if="canWechatNative"
              :disabled="loading"
              class="w-full py-3 rounded-xl bg-[#07C160] text-white font-semibold disabled:opacity-60"
              @click="pay('jsapi')"
            >
              <span v-if="loading">处理中…</span>
              <span v-else>微信支付</span>
            </button>
            <button
              v-if="methods.includes('mweb') && !isWechat"
              :disabled="loading"
              class="w-full py-3 rounded-xl bg-[#07C160] text-white font-semibold disabled:opacity-60"
              @click="pay('mweb')"
            >手机微信支付</button>
            <button
              v-if="methods.includes('native') && (isMobile || isWechat)"
              :disabled="loading"
              class="w-full py-3 rounded-xl border border-slate-300 text-slate-700 font-medium disabled:opacity-60"
              @click="pay('native')"
            >使用二维码支付</button>
            <button
              v-if="methods.includes('native') && !isMobile && !isWechat && !qrImage"
              :disabled="loading"
              class="w-full py-3 rounded-xl bg-[#07C160] text-white font-semibold disabled:opacity-60"
              @click="pay('native')"
            >生成支付二维码</button>
          </div>

          <div class="mt-4 text-center text-xs text-slate-400">
            支付状态：{{ statusText }} · 页面将自动刷新
          </div>
        </template>
      </div>

      <div class="mt-4 text-center text-xs text-slate-400">
        {{ errorMsg || '请勿在支付过程中关闭页面' }}
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import QRCode from 'qrcode'
import { cashierInfo, cashierPay, cashierStatus } from '@/api/cashier'

const route = useRoute()
const ct = ref('')
const merchant = ref('')
const name = ref('')
const outTradeNo = ref('')
const moneyText = ref('0.00')
const status = ref(0)
const methods = ref<string[]>([])
const wxOauthOn = ref(false)
const env = ref('pc')
const qrImage = ref('')
const loading = ref(false)
const errorMsg = ref('')
const paid = ref(false)
let pollTimer: number | null = null

const isWechat = computed(() => env.value === 'wechat')
const isMobile = computed(() => env.value === 'mobile' || env.value === 'wechat')
const canWechatNative = computed(() => methods.value.includes('jsapi') && !qrImage.value)
const statusText = computed(() => ({ 0: '待支付', 1: '已支付', 2: '已退款', 3: '已冻结' } as Record<number, string>)[status.value] || '未知')

function goBack() {
  const ru = String(route.query.return_url || '')
  if (ru && /^https?:\/\//i.test(ru)) window.location.href = ru
  else window.history.back()
}

async function loadInfo() {
  const res: any = await cashierInfo(ct.value)
  if (res.code !== 0) {
    errorMsg.value = res.msg || '收银凭证无效'
    return
  }
  const d = res.data
  merchant.value = d.merchant
  name.value = d.name
  outTradeNo.value = d.out_trade_no
  moneyText.value = d.money_text
  status.value = Number(d.status)
  methods.value = d.methods || []
  wxOauthOn.value = !!d.wx_oauth_on
  env.value = d.env || 'pc'
  if (status.value === 1 || status.value === 2) paid.value = true
}

async function pay(method: string) {
  errorMsg.value = ''
  loading.value = true
  try {
    const codeInQuery = String(route.query.code || '')
    const res: any = await cashierPay({ ct: ct.value, method, code: codeInQuery || undefined })
    if (res.code !== 0) {
      errorMsg.value = res.msg || '发起支付失败'
      return
    }
    if (res.paid) { paid.value = true; return }
    if (res.need_oauth && res.auth_url) {
      window.location.href = res.auth_url
      return
    }
    const result = res.result || {}
    const type = String(result.Type || result.type || '').toLowerCase()
    if (type === 'qrcode' && result.URL) {
      qrImage.value = await QRCode.toDataURL(result.URL, { width: 220, margin: 1 })
      startPoll()
      return
    }
    if (type === 'jump' && result.URL) {
      window.location.href = result.URL
      return
    }
    if (type === 'jsapi' && result.Data) {
      invokeJsapi(result.Data)
      startPoll()
      return
    }
    if (result.URL) {
      window.location.href = result.URL
      return
    }
    startPoll()
  } catch (e: any) {
    errorMsg.value = e?.message || '发起支付失败'
  } finally {
    loading.value = false
  }
}

function invokeJsapi(data: any) {
  const run = () => {
    const wx = (window as any).WeixinJSBridge
    if (!wx) { errorMsg.value = '请在微信中打开本页面完成支付'; return }
    wx.invoke('getBrandWCPayRequest', data, (r: any) => {
      if (r && r.err_msg === 'get_brand_wcpay_request:ok') { pollOnce() }
      else if (r && r.err_msg === 'get_brand_wcpay_request:cancel') { errorMsg.value = '已取消支付' }
    })
  }
  if ((window as any).WeixinJSBridge) run()
  else document.addEventListener('WeixinJSBridgeReady', run, false)
}

async function pollOnce() {
  try {
    const res: any = await cashierStatus(ct.value)
    if (res.code === 0 && Number(res.data.status) === 1) { paid.value = true; stopPoll() }
  } catch { /* ignore */ }
}

function startPoll() {
  if (pollTimer) return
  pollTimer = window.setInterval(pollOnce, 3000)
}
function stopPoll() {
  if (pollTimer) { window.clearInterval(pollTimer); pollTimer = null }
}

onMounted(async () => {
  ct.value = String(route.query.ct || '')
  if (!ct.value) { errorMsg.value = '缺少收银凭证，请返回重新发起支付'; return }
  await loadInfo()
  if (paid.value) return
  // 微信授权回跳带 code：自动用 jsapi 完成支付
  const code = String(route.query.code || '')
  if (code && methods.value.includes('jsapi')) {
    await pay('jsapi')
    return
  }
  // 环境自动选择最佳支付方式
  if (env.value === 'wechat' && methods.value.includes('jsapi')) {
    if (wxOauthOn.value) { await pay('jsapi') }
    else { startPoll() }
    return
  }
  if (env.value === 'mobile' && methods.value.includes('mweb')) { await pay('mweb'); return }
  if (methods.value.includes('native')) { await pay('native'); return }
  if (methods.value.length) await pay(methods.value[0])
  startPoll()
})

onBeforeUnmount(stopPoll)
</script>
