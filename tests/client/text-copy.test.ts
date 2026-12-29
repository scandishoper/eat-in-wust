import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import { describe, expect, it, vi } from 'vitest'

function setup(content: string, canReport = false, canDelete = false) {
  const wx = { setClipboardData: vi.fn(), showToast: vi.fn(), showActionSheet: vi.fn() }
  const exports: any = {}
  const compile = (file: string) => ts.transpileModule(readFileSync(new URL(file, import.meta.url), 'utf8'), { compilerOptions: { module: ts.ModuleKind.CommonJS } }).outputText
  runInNewContext(compile('../../miniprogram/services/clipboard.ts'), { exports, wx })
  let component: any
  let sheetDefinition: any
  runInNewContext(compile('../../miniprogram/components/comment-action-sheet/index.ts'), { exports: {}, require: () => exports, wx, Component: (value: any) => { sheetDefinition = value } })
  const sheet: any = { data: { ...sheetDefinition.data }, setData(values: object) { Object.assign(this.data, values) } }
  Object.entries(sheetDefinition.methods).forEach(([name, method]: [string, any]) => { sheet[name] = method.bind(sheet) })
  const selectComponent = vi.fn(() => sheet)
  runInNewContext(compile('../../miniprogram/components/comment-actions/index.ts'), { exports: {}, getCurrentPages: () => [{ selectComponent }], Component: (value: any) => { component = value } })
  const instance = { data: { content, canReport, canDelete }, triggerEvent: vi.fn() }
  const act = (method: string) => method === 'onOpen' ? component.methods.onOpen.call(instance) : sheet[method]()
  act('onOpen')
  return { wx, instance, sheet, selectComponent, copyText: exports.copyText, act, hide: () => sheetDefinition.pageLifetimes.hide.call(sheet) }
}

describe('text copy and comment actions', () => {
  it('copies the full original comment, including newlines, without triggering destructive actions', () => {
    const { wx, instance, act, sheet } = setup(' 第一行\n第二行🙂 ', true, false)
    act('onOpen')
    expect(sheet.data.visible).toBe(true)
    expect(wx.setClipboardData).not.toHaveBeenCalled()
    act('onCopy')
    expect(sheet.data.visible).toBe(false)
    expect(wx.setClipboardData.mock.calls[0]?.[0].data).toBe(' 第一行\n第二行🙂 ')
    expect(instance.triggerEvent).not.toHaveBeenCalled()
    expect(wx.showToast).not.toHaveBeenCalled()
  })
  it('hides copy for image-only comments and preserves report/delete routing', () => {
    const { act, instance, wx } = setup('', false, true)
    act('onReport')
    expect(instance.triggerEvent).not.toHaveBeenCalled()
    act('onRemove')
    expect(instance.triggerEvent).toHaveBeenCalledWith('remove')
    expect(wx.setClipboardData).not.toHaveBeenCalled()
  })
  it('clears pending actions on hide and replaces an earlier selection', () => {
    const { sheet, act, wx, hide, selectComponent } = setup('旧评论')
    expect(selectComponent).toHaveBeenCalledWith('#comment-action-sheet')
    sheet.open({ content: '新评论', canReport: false, canDelete: false })
    act('onCopy')
    expect(wx.setClipboardData.mock.calls[0]?.[0].data).toBe('新评论')
    act('onOpen')
    hide()
    act('onCopy')
    expect(wx.setClipboardData).toHaveBeenCalledTimes(1)
    expect(sheet.data.visible).toBe(false)
  })
  it('only copies on selection and reports failures once', () => {
    const { wx, act, copyText } = setup('评论')
    expect(wx.setClipboardData).not.toHaveBeenCalled()
    copyText('   ')
    expect(wx.setClipboardData).not.toHaveBeenCalled()
    act('onCopy')
    wx.setClipboardData.mock.calls[0]?.[0].fail()
    expect(wx.showToast).toHaveBeenCalledTimes(1)
  })
  it('closes the menu without copying and preserves report permissions', () => {
    const { wx, act, instance, sheet } = setup('评论', true, false)
    act('onOpen')
    act('close')
    expect(sheet.data.visible).toBe(false)
    act('onRemove')
    expect(instance.triggerEvent).not.toHaveBeenCalled()
    act('onOpen')
    act('onReport')
    expect(instance.triggerEvent).toHaveBeenCalledWith('report')
    expect(wx.setClipboardData).not.toHaveBeenCalled()
  })
})
