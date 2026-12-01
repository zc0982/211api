interface SubscriptionWalletQuoteInput {
  price: number
  deductibleBalance: number
  useBalance: boolean
  online: boolean
  minimum: number
  maximum?: number
  dailyRemaining?: number
  fractionDigits: number
  feeRate: number
  exchangeRate: number
}

function decimalRatio(value: number): [bigint, bigint] {
  const [base, exponent = '0'] = value.toString().split('e')
  const [whole, fraction = ''] = base.split('.')
  const shift = Number(exponent) - fraction.length
  const mantissa = BigInt(whole + fraction)
  return shift >= 0
    ? [mantissa * 10n ** BigInt(shift), 1n]
    : [mantissa, 10n ** BigInt(-shift)]
}

export function quoteSubscriptionWallet(input: SubscriptionWalletQuoteInput) {
  const price = Math.round(input.price * 100)
  const available = input.useBalance ? Math.min(price, Math.round(input.deductibleBalance * 100)) : 0
  if (price > 0 && available === price) {
    return { balanceAmount: price / 100, gatewayAmount: 0, gatewayFee: 0, walletOnly: true, minimumLimited: false, available: true }
  }
  if (!input.online) {
    return { balanceAmount: available / 100, gatewayAmount: (price - available) / 100, gatewayFee: 0, walletOnly: false, minimumLimited: false, available: false }
  }

  const factor = 10n ** BigInt(input.fractionDigits)
  const [rate, rateDivisor] = decimalRatio(input.exchangeRate)
  const [feeRate, feeDivisor] = decimalRatio(input.feeRate)
  const baseDivisor = 100n * rateDivisor
  const feeDenominator = 100n * feeDivisor
  if (!input.useBalance && input.exchangeRate === 1 && (BigInt(price) * factor) % baseDivisor !== 0n) {
    return { balanceAmount: 0, gatewayAmount: 0, gatewayFee: 0, walletOnly: false, minimumLimited: false, available: false }
  }
  function gatewayPay(deduction: number) {
    const product = BigInt(price - deduction) * factor * rate
    const base = (product + baseDivisor / 2n) / baseDivisor
    const fee = (base * feeRate + feeDenominator - 1n) / feeDenominator
    return { amount: Number(base + fee) / Number(factor), fee: Number(fee) / Number(factor) }
  }

  let low = 0
  let high = available
  while (low < high) {
    const mid = Math.floor((low + high + 1) / 2)
    const { amount } = gatewayPay(mid)
    if (amount > 0 && amount >= input.minimum) low = mid
    else high = mid - 1
  }
  const gateway = gatewayPay(low)
  return {
    balanceAmount: low / 100,
    gatewayAmount: gateway.amount,
    gatewayFee: gateway.fee,
    walletOnly: false,
    minimumLimited: low < available,
    available: gateway.amount > 0 && gateway.amount >= input.minimum &&
      (!input.maximum || gateway.amount <= input.maximum) &&
      (input.dailyRemaining === undefined || gateway.amount <= input.dailyRemaining),
  }
}
