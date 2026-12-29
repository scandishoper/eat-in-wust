import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import { describe, expect, it, vi } from 'vitest'

describe('half star selector', () => {
  function component(disabled = false) {
    let definition: any
    const source = readFileSync(new URL('../../miniprogram/components/half-rating/index.ts', import.meta.url), 'utf8')
    runInNewContext(ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS } }).outputText, { Component: (value: unknown) => { definition = value } })
    return { data: { disabled }, triggerEvent: vi.fn(), select: definition.methods.onSelect }
  }
  it('emits the exact half point selection', () => {
    const selector = component()
    selector.select.call(selector, { currentTarget: { dataset: { value: 3.5 } } })
    expect(selector.triggerEvent).toHaveBeenCalledWith('change', { value: 3.5 })
  })
  it('does not change a score during submission', () => {
    const selector = component(true)
    selector.select.call(selector, { currentTarget: { dataset: { value: 4.5 } } })
    expect(selector.triggerEvent).not.toHaveBeenCalled()
  })
  it('rejects unsupported fractions and out of range values', () => {
    const selector = component()
    for (const value of [0, 0.5, 3.2, 5.5, NaN]) selector.select.call(selector, { currentTarget: { dataset: { value } } })
    expect(selector.triggerEvent).not.toHaveBeenCalled()
  })
})
