import { describe, expect, it } from 'vitest'
import { currencySymbol, formatOrderPaymentAmount, formatPaymentAmount, paymentBaseAmount } from '../currency'

describe('formatPaymentAmount', () => {
  it('uses the currency default fraction digits', () => {
    expect(formatPaymentAmount(100, 'JPY', 'en-US')).not.toContain('.00')
    expect(formatPaymentAmount(100, 'KRW', 'en-US')).not.toContain('.00')
    expect(formatPaymentAmount(100, 'HKD', 'en-US')).toContain('.00')
  })
})

describe('currencySymbol', () => {
  it('maps common payment currencies and falls back safely', () => {
    expect(currencySymbol('USD')).toBe('$')
    expect(currencySymbol('cny')).toBe('¥')
    expect(currencySymbol('EUR')).toBe('€')
    expect(currencySymbol('')).toBe('¥')
    expect(currencySymbol('XYZ')).toBe('XYZ')
  })
})

describe('gateway precision', () => {
  it('keeps three decimal payment and fee amounts alongside older formats', () => {
    expect(formatOrderPaymentAmount(0.251, 'KWD')).toBe('KWD 0.251')
    expect(paymentBaseAmount(0.251, 0.4, 'KWD')).toBe(0.250)
    expect(formatOrderPaymentAmount(20, 'JPY')).toBe('¥20')
    expect(formatOrderPaymentAmount(20.5, 'CNY')).toBe('¥20.50')
  })
})
