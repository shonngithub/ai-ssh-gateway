import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { createRoot } from 'react-dom/client'
import './style.css'

interface Device {
  alias: string; name: string; host: string; port: number; user: string
  platform: string; note: string; fingerprint: string; enabled: boolean; require_approval: boolean
}
interface Grant { status: string; remaining_seconds: number; devices: string[] }
interface Client {
  id: string; name: string; devices: string[]; enabled: boolean; last_used: string
  authorization: Grant
}
interface Audit {
  time: string; event: string; client?: string; device?: string; result?: string
  command?: string; task_id?: string; milliseconds?: number
}
interface Approval { task_id: string; client: string; device: string; user: string; command: string; expires: string }
interface ApprovalSnapshot { revision: number; items: Approval[] }
interface Snapshot { devices: Device[]; clients: Client[]; audit: Audit[]; approvals?: Approval[] }
interface WireReply { status: number; body: string }

const desktop = location.hostname === 'wails.localhost'
const blankDevice: Device = {
  alias: '', name: '', host: '', port: 22, user: '', platform: 'linux', note: '',
  fingerprint: '', enabled: true, require_approval: false,
}
const statusLabels: Record<string, string> = {
  LOCKED: '已锁定', AUTHORIZED: '已授权', REVOKED: '已撤销', EXPIRED: '已到期',
  DENIED: '已拒绝', RUNNING: '运行中', SUCCESS: '成功', FAILED: '失败',
  CANCELLED: '已取消', UNKNOWN: '远端状态未知', PENDING_APPROVAL: '待审批',
}

async function native(method: string, ...args: unknown[]) {
  const runtime = '/wails/runtime.js'
  const { Call } = await import(/* @vite-ignore */ runtime)
  return Call.ByName('main.DesktopGateway.' + method, ...args)
}

function time(value?: string) {
  return value ? new Date(value).toLocaleString('zh-CN', {hour12: false}) : '—'
}

function App() {
  const [tab, setTab] = useState('clients')
  const [state, setState] = useState<Snapshot>()
  const [approvalItems, setApprovalItems] = useState<Approval[]>()
  const [approvalAlert, setApprovalAlert] = useState(false)
  const [adminToken, setAdminToken] = useState('')
  const [loginToken, setLoginToken] = useState('')
  const [notice, setNotice] = useState('') 
  const [problem, setProblem] = useState('')
  const [busy, setBusy] = useState(false)
  const [token, setToken] = useState('')
  const [tokenOwner, setTokenOwner] = useState('')
  const [existingToken, setExistingToken] = useState('')
  const connectionDialog = useRef<HTMLDialogElement>(null)
  const tokenInput = useRef<HTMLInputElement>(null)
  const promptInput = useRef<HTMLTextAreaElement>(null)
  const [showPrompt, setShowPrompt] = useState(false)
  const [testedDevice, setTestedDevice] = useState<Device>()
  const [draftTestError, setDraftTestError] = useState('')
  const [auditFilter, setAuditFilter] = useState('')
  const [task, setTask] = useState<Record<string, unknown>>()
  const [device, setDevice] = useState<Device>()
  const [editingDevice, setEditingDevice] = useState(false)
  const [candidate, setCandidate] = useState('')
  const [privateKeyMode, setPrivateKeyMode] = useState(false)
  const [password, setPassword] = useState('')
  const [privateKey, setPrivateKey] = useState('')
  const [passphrase, setPassphrase] = useState('')
  const [client, setClient] = useState<{id?: string; name: string; devices: string[]; enabled: boolean}>()
  const [grant, setGrant] = useState<{id: string; devices: string[]; minutes: number}>()

  async function api<T>(path: string, method = 'GET', input?: unknown, activeToken = adminToken): Promise<T> {
    const body = input === undefined ? '' : JSON.stringify(input)
    let response: WireReply
    if (desktop) {
      response = await native('Admin', method, '/admin/v1' + path, body)
    } else {
      const result = await fetch('/admin/v1' + path, {
        method, body: body || undefined,
        headers: { Authorization: 'Bearer ' + activeToken, 'Content-Type': 'application/json' },
      })
      response = {status: result.status, body: await result.text()}
    }
    if (response.status === 401) throw new Error('管理员 Token 无效')
    let value
    try { value = JSON.parse(response.body) } catch { throw new Error('管理服务响应无效') }
    if (response.status >= 400) throw new Error(value.error || '操作失败')
    return value as T
  }

  useEffect(() => {
    if (!desktop && !adminToken) return
    let live = true
    async function refresh() {
      try {
        const next = await api<Snapshot>('/state')
        if (live) setState(next)
      } catch (error) {
        if (!live) return
        if (desktop) {
          const status = await native('Status').catch(() => undefined)
          if (live && status?.error) { setProblem(status.error); return }
        }
        if (live) setProblem(String((error as Error).message))
      }
    }
    void refresh()
    const timer = window.setInterval(() => void refresh(), 3000)
    return () => { live = false; window.clearInterval(timer) }
  }, [adminToken])

  useEffect(() => {
    if (!desktop && !adminToken) return
    let live = true
    let revision = Number.MAX_SAFE_INTEGER
    let seen = new Set<string>()
    async function watch() {
      while (live) {
        try {
          const next = await api<ApprovalSnapshot>('/approval-events?revision=' + revision)
          if (!live) return
          revision = next.revision
          setApprovalItems(next.items)
          if (next.items.some(item => !seen.has(item.task_id))) setApprovalAlert(true)
          if (next.items.length === 0) setApprovalAlert(false)
          seen = new Set(next.items.map(item => item.task_id))
        } catch {
          if (live) await new Promise(resolve => setTimeout(resolve, 1500))
        }
      }
    }
    void watch()
    return () => { live = false }
  }, [adminToken])

  async function proceed(operation: () => Promise<void>, success = '') {
    setBusy(true)
    setProblem('')
    setNotice('')
    try {
      await operation()
      setNotice(success)
    } catch (error) {
      setProblem((error as Error).message)
    } finally {
      setBusy(false)
    }
  }

  function action(path: string, method: string, input: unknown, success: string) {
    void proceed(async () => {
      await api(path, method, input)
      setState(await api<Snapshot>('/state'))
    }, success)
  }

  useEffect(() => {
    if (testedDevice && !connectionDialog.current?.open) connectionDialog.current?.showModal()
  }, [testedDevice])

  function testConnection(item: Device) {
    void proceed(async () => {
      await api('/devices/' + encodeURIComponent(item.alias) + '/test', 'POST')
      setTestedDevice(item)
    })
  }

  async function copyClientToken() {
    try {
      await navigator.clipboard.writeText(token)
      setNotice('已复制客户端 Token')
    } catch {
      tokenInput.current?.focus()
      tokenInput.current?.select()
      setNotice('已选中 Token，请按 Ctrl+C 复制。')
    }
  }

  function openToken(id: string, value: string) {
    setTokenOwner(id)
    setToken(value)
    setExistingToken('')
    setShowPrompt(false)
  }

  function devicePayload(item: Device) {
    const secret = privateKeyMode ? (privateKey ? {private_key: privateKey, passphrase} : undefined)
      : (password ? {password} : undefined)
    return {...item, name: item.name || item.alias, secret}
  }

  function testDraft(item: Device, form: HTMLFormElement | null) {
    setDraftTestError('')
    if (!form?.reportValidity()) return
    const payload = devicePayload(item)
    void proceed(async () => {
      try {
        await api('/device-test', 'POST', payload)
        setTestedDevice(item)
      } catch (error) {
        setDraftTestError((error as Error).message)
      }
    })
  }

  function editDevice(value?: Device) {
    setDraftTestError('')
    setDevice(value ? {...value} : {...blankDevice})
    setEditingDevice(Boolean(value))
    setPassword('')
    setPrivateKey('')
    setPassphrase('')
    setPrivateKeyMode(false)
    setCandidate('')
  }

  function saveDevice(event: FormEvent) {
    event.preventDefault()
    if (!device) return
    void proceed(async () => {
      await api('/devices/' + encodeURIComponent(device.alias), 'PUT', devicePayload(device))
      setDevice(undefined)
      setPassword('')
      setPrivateKey('')
      setPassphrase('')
      setState(await api<Snapshot>('/state'))
    }, '设备已保存')
  }

  function saveClient(event: FormEvent) {
    event.preventDefault()
    if (!client) return
    void proceed(async () => {
      const result = await api<{client?: Client; token?: string}>(client.id ? '/clients/' + client.id : '/clients', client.id ? 'PUT' : 'POST',
        {name:client.name,devices:client.devices,enabled:client.enabled})
      if (result.client && result.token) openToken(result.client.id, result.token)
      setClient(undefined)
      setState(await api<Snapshot>('/state'))
    },'客户端已保存')
  }

  const deviceFormBody = device && <>
    <div className="fields">
      <label>服务器标识<input required readOnly={editingDevice} pattern="[a-z0-9][a-z0-9_\-]{0,47}" maxLength={48} aria-describedby="device-alias-help" value={device.alias} placeholder="nas" onChange={event => setDevice({...device, alias:event.target.value})}/>
        <small id="device-alias-help">AI 调用 SSH 工具时会把它填入 <code>device</code>。使用小写字母、数字、短横线或下划线，以字母或数字开头。保存后固定。</small></label>
      <label>主机或 IP<input required value={device.host} onChange={event => {setDevice({...device, host:event.target.value}); setCandidate('')}}/></label>
      <label>SSH 端口<input type="number" min="1" max="65535" required value={device.port} onChange={event => {setDevice({...device, port:Number(event.target.value)}); setCandidate('')}}/></label>
      <label>SSH 用户名<input required value={device.user} autoComplete="off" onChange={event => setDevice({...device, user:event.target.value})}/></label>
      <label>系统<select value={device.platform} onChange={event => setDevice({...device, platform:event.target.value})}>{['linux','dsm','openwrt','wsl','windows'].map(platform => <option key={platform}>{platform}</option>)}</select></label>
    </div>
    <label>已核验的 Host Key 指纹<input required value={device.fingerprint} placeholder="SHA256:…" onChange={event => setDevice({...device, fingerprint:event.target.value})}/></label>
    <div className="buttons"><button type="button" className="quiet" disabled={busy || !device.host} onClick={() =>
      void proceed(async () => {
        const result = await api<{fingerprint:string}>('/host-key','POST', {host:device.host, port:device.port})
        setCandidate(result.fingerprint)
      })}>读取远端指纹</button></div>
    {candidate && <div className="notice"><code>{candidate}</code><p>请通过服务器管理员或控制台核验此指纹。</p>
      <button type="button" onClick={() => { if (confirm('确认该指纹与可信来源一致？')) {setDevice({...device,fingerprint:candidate}); setCandidate('')} }}>确认使用此指纹</button></div>}
    <label>凭据类型<select value={privateKeyMode ? 'key' : 'password'} onChange={event => setPrivateKeyMode(event.target.value === 'key')}><option value="password">密码</option><option value="key">SSH 私钥</option></select></label>
    {privateKeyMode ? <>
      <label>SSH 私钥<textarea value={privateKey} onChange={event => setPrivateKey(event.target.value)} spellCheck={false} autoComplete="off"/></label>
      <label>私钥口令<input type="password" autoComplete="new-password" value={passphrase} onChange={event => setPassphrase(event.target.value)}/></label>
    </> : <label>SSH 密码<input type="password" autoComplete="new-password" value={password} onChange={event => setPassword(event.target.value)}/></label>}
    {editingDevice && <small>不填凭据可保留现有凭据。修改主机、端口、SSH 用户名或指纹时须重新填写。</small>}
    <label>备注<input value={device.note} onChange={event => setDevice({...device, note:event.target.value})}/></label>
    <label className="check"><input type="checkbox" checked={device.enabled} onChange={event => setDevice({...device, enabled:event.target.checked})}/> 启用设备</label>
    <label className="check"><input type="checkbox" checked={device.require_approval} onChange={event => setDevice({...device, require_approval:event.target.checked})}/> 非读取操作需人工审批</label>
    {draftTestError && <p className="error" role="alert">{draftTestError}</p>}
    <div className="buttons"><button disabled={busy}>保存服务器</button>
      <button type="button" className="quiet" disabled={busy} onClick={event => testDraft(device, event.currentTarget.form)}>测试连接</button>
      <button type="button" className="quiet" disabled={busy} onClick={() => {setDevice(undefined);setPassword('');setPrivateKey('');setPassphrase('')}}>取消</button></div>
  </>

  const clientFields = client && state && <>
    <label>名称<input required value={client.name} onChange={event => setClient({...client,name:event.target.value})}/></label>
    <fieldset><legend>允许访问的服务器</legend>{state.devices.map(item =>
      <label className="check" key={item.alias}><input type="checkbox" checked={client.devices.includes(item.alias)} onChange={event => setClient({...client,devices:event.target.checked ? [...client.devices,item.alias] : client.devices.filter(alias => alias !== item.alias)})}/> {item.alias}</label>)}</fieldset>
    <label className="check"><input type="checkbox" checked={client.enabled} onChange={event => setClient({...client,enabled:event.target.checked})}/> 启用客户端</label>
  </>

  const clientName = (id?: string) => state?.clients.find(item => item.id === id)?.name ?? id ?? '—'
  const mcpURL = desktop ? 'http://127.0.0.1:18822/mcp' : location.origin + '/mcp'
  const mcpPrompt = `请在当前 AI 客户端中配置以下 MCP 服务。

服务名称：ai-ssh-gateway
传输方式：Streamable HTTP
服务地址：${mcpURL}
认证请求头：
Authorization: Bearer ${token}

请使用当前客户端支持的配置格式和密钥存储方式，保留其他 MCP 服务。不要在回复、日志或共享文件中回显 Token。若当前客户端无法直接修改设置，请给出具体设置步骤，Token 使用占位符。配置完毕后调用 list_servers 验证接入。`

  async function copyMcpPrompt() {
    try {
      await navigator.clipboard.writeText(mcpPrompt)
      setNotice('已复制 MCP 配置提示词')
    } catch {
      setShowPrompt(true)
    }
  }

  useEffect(() => {
    if (!showPrompt) return
    promptInput.current?.focus()
    promptInput.current?.select()
  }, [showPrompt])

  const allowedDevice = (alias: string) => state?.devices.find(item => item.alias === alias)?.enabled
  const pendingApprovals = approvalItems ?? state?.approvals ?? []

  return (
    <main>
      {approvalAlert && pendingApprovals.length > 0 && <aside className="approval-toast" aria-label="待审批提醒">
        <p role="status">有 {pendingApprovals.length} 项待审批操作</p>
        <div className="buttons">
          <button onClick={() => {
            setTab('clients')
            setApprovalAlert(false)
            requestAnimationFrame(() => document.getElementById('pending-approvals')?.scrollIntoView())
          }}>查看待审批</button>
          <button className="quiet" onClick={() => setApprovalAlert(false)}>关闭提醒</button>
        </div>
      </aside>}
      <dialog ref={connectionDialog} className="connection-dialog" aria-labelledby="connection-title" onClose={() => setTestedDevice(undefined)}>
        <h2 id="connection-title">SSH 连接成功</h2>
        {testedDevice && <p><strong>{testedDevice.alias}</strong> 的主机指纹和 SSH 认证验证通过。</p>}
        <form method="dialog"><button autoFocus>确定</button></form>
      </dialog>
      <header>
        <div className="mark" aria-hidden="true" />
        <span>AI SSH Gateway Lite</span>
        {desktop && <button className="quiet" onClick={() => void native('HideToTray')}>隐藏到托盘</button>}
        {!desktop && adminToken && <button className="quiet" onClick={() => {
          setAdminToken(''); setState(undefined); setApprovalItems(undefined); setApprovalAlert(false); openToken('', ''); setTask(undefined); setProblem(''); setNotice('')
        }}>退出管理</button>}
      </header>
      {!desktop && !adminToken ? <section>
        <h1>管理员登录</h1>
        <form className="panel editor" onSubmit={event => {
          event.preventDefault()
          void proceed(async () => {
            setState(await api<Snapshot>('/state', 'GET', undefined, loginToken.trim()))
            setAdminToken(loginToken.trim())
            setLoginToken('')
          })
        }}>
          <label>管理员 Token<input type="password" autoComplete="off" required value={loginToken} onChange={event => setLoginToken(event.target.value)} /></label>
          <button disabled={busy}>登录</button>
          {problem && <p className="error" role="alert">{problem}</p>}
        </form>
      </section> : <section>
        <h1>网关管理</h1>
        <p className="description">MCP <code>{mcpURL}</code></p>
        <nav aria-label="管理页面">
          {[['clients','客户端与授权'],['devices','服务器'],['audit','操作记录']].map(([id,label]) =>
            <button className={tab === id ? '' : 'quiet'} key={id} onClick={() => {setTab(id); setProblem(''); setNotice('')}}>{label}</button>)}
        </nav>
        {problem && <p className="error" role="alert">{problem}</p>}
        {notice && <p role="status">{notice}</p>}
        {!state && !problem && <p>正在读取网关状态…</p>}
        {state && tab === 'devices' && <>
          <div className="bar"><h2>服务器</h2><button onClick={() => editDevice()}>添加服务器</button></div>
          {device && !device.alias && <form className="panel editor" onSubmit={saveDevice}>
            {deviceFormBody}
          </form>}
          {state.devices.length === 0 && <p>尚未登记服务器。</p>}
          {state.devices.map(item => <article className="panel item" key={item.alias}>
            <div><strong>{item.alias}</strong> <span>{item.enabled ? '已启用' : '已禁用'}</span><p>{item.user}@{item.host}:{item.port}</p></div>
            <div className="buttons">
              <button className="quiet" onClick={() => editDevice(item)}>编辑</button>
              <button className="quiet" disabled={busy} onClick={() => testConnection(item)}>测试连接</button>
              <button className="quiet danger" disabled={busy} onClick={() => {if (confirm('删除服务器及其加密凭据？')) action('/devices/' + item.alias,'DELETE',undefined,'服务器已删除')}}>删除</button>
            </div>
            {device && device.alias === item.alias && <form className="item-expand editor" onSubmit={saveDevice}>
              {deviceFormBody}
            </form>}
          </article>)}
        </>}
        {state && tab === 'clients' && <>
          <div className="bar"><h2>AI 客户端</h2><button onClick={() => setClient({name:'', devices:[], enabled:true})}>添加客户端</button></div>
          <details className="panel mcp-guide" open={state.clients.length === 0 || undefined}>
            <summary>MCP 接入步骤</summary>
            <ol>
              <li>添加客户端并勾选允许访问的服务器，再从客户端卡片查看并复制 Token。</li>
              <li>在 AI 客户端添加 MCP 服务，选择 Streamable HTTP。地址填 <code>{mcpURL}</code>，请求头 <code>Authorization</code> 填 <code>Bearer &lt;客户端 Token&gt;</code>。</li>
              <li>回到本页点「临时授权」，选择设备和时长。在 AI 客户端调用 <code>list_servers</code> 检查连接。</li>
            </ol>
            <p>使用 STDIO 时，命令填 <code>asg.exe</code> 的实际路径，参数填 <code>mcp stdio</code>，环境变量 <code>ASG_TOKEN</code> 填客户端 Token。网关使用其他地址时，同时设置 <code>ASG_URL</code>。</p>
            <p>同一客户端的 Token 长期有效。重启或授权到期后重新开启临时授权即可，AI 客户端继续使用原配置。</p>
          </details>
          {client && !client.id && <form className="panel editor" onSubmit={saveClient}>
            {clientFields}
            <div className="buttons"><button disabled={busy}>保存客户端</button><button type="button" className="quiet" onClick={() => setClient(undefined)}>取消</button></div>
          </form>}
          {grant && <form className="panel editor" onSubmit={event => {
            event.preventDefault()
            const current = state.clients.find(item => item.id === grant.id)
            if (current?.authorization.status === 'AUTHORIZED' && !confirm('用新的授权窗口替换当前授权？')) return
            void proceed(async () => {
              await api('/grants/' + grant.id, 'PUT', {minutes:grant.minutes,devices:grant.devices})
              setGrant(undefined)
              setState(await api<Snapshot>('/state'))
            }, '临时授权已开启')
          }}>
            <strong>{clientName(grant.id)}</strong>
            <label>授权时长<select value={grant.minutes} onChange={event => setGrant({...grant,minutes:Number(event.target.value)})}>{[1,5,10,30].map(minutes => <option value={minutes} key={minutes}>{minutes} 分钟</option>)}</select></label>
            <fieldset><legend>本次授权设备</legend>{state.clients.find(item => item.id === grant.id)?.devices.filter(allowedDevice).map(alias =>
              <label className="check" key={alias}><input type="checkbox" checked={grant.devices.includes(alias)} onChange={event => setGrant({...grant,devices:event.target.checked ? [...grant.devices,alias] : grant.devices.filter(item => item !== alias)})}/> {alias}</label>)}</fieldset>
            <div className="buttons"><button disabled={busy || grant.devices.length === 0}>开启授权</button><button type="button" className="quiet" onClick={() => setGrant(undefined)}>取消</button></div>
          </form>}
          {state.clients.length === 0 && <p>尚未创建 AI 客户端。添加服务器后，为每个客户端分配设备和独立 Token。</p>}
          {state.clients.map(item => <article className="panel item" key={item.id}>
            <div><strong>{item.name}</strong> <span>{item.enabled ? statusLabels[item.authorization.status] : '已禁用'}</span>
              <p>{item.devices.join('、') || '无设备'} {item.authorization.status === 'AUTHORIZED' && ' · 剩余 ' + item.authorization.remaining_seconds + ' 秒'}</p></div>
            <div className="buttons">
              <button disabled={!item.enabled || !item.devices.some(allowedDevice)} onClick={() => setGrant({id:item.id,minutes:5,devices:item.devices.filter(allowedDevice)})}>临时授权</button>
              <button className="quiet danger" disabled={busy || item.authorization.status !== 'AUTHORIZED'} onClick={() => action('/grants/' + item.id,'DELETE',undefined,'授权已撤销')}>立即撤销</button>
              <button className="quiet" onClick={() => setClient(item)}>编辑</button>
              <button className="quiet" disabled={busy} onClick={() => {
                if (tokenOwner === item.id) {openToken('', '');return}
                void proceed(async () => {
                  const result = await api<{token: string}>('/clients/' + item.id + '/token', 'POST')
                  openToken(item.id, result.token)
                })
              }}>{tokenOwner === item.id ? '隐藏 Token' : '查看 Token'}</button>
              <button className="quiet" disabled={busy} onClick={() => {
                if (!confirm('只在 Token 遗失或泄露时重置。继续后旧 Token 会立即失效，当前授权会被撤销，AI 客户端需要换用新 Token。确定重置？')) return
                void proceed(async () => {
                  const result = await api<{token:string}>('/clients/' + item.id + '/rotate','POST')
                  openToken(item.id, result.token)
                  setState(await api<Snapshot>('/state'))
                },'Token 已重置')
              }}>重置 Token</button>
              <button className="quiet danger" disabled={busy} onClick={() => {if (confirm('删除此客户端并撤销授权？')) {
                if (tokenOwner === item.id) openToken('', '')
                action('/clients/' + item.id,'DELETE',undefined,'客户端已删除')
              }}}>删除</button>
            </div>
            {client && client.id === item.id && <form className="item-expand editor" onSubmit={saveClient}>
              {clientFields}
              <div className="buttons"><button disabled={busy}>保存客户端</button><button type="button" className="quiet" onClick={() => setClient(undefined)}>取消</button></div>
            </form>}
            {tokenOwner === item.id && <div className="item-expand editor">
              {token ? <>
                <label>客户端 Token<input ref={tokenInput} readOnly value={token} onFocus={event => event.target.select()}/></label>
                <div className="buttons">
                  <button onClick={() => void copyClientToken()}>复制 Token</button>
                  <button className="quiet" onClick={() => void copyMcpPrompt()}>生成 MCP 配置提示词</button>
                </div>
                {showPrompt && <label>请按 Ctrl+C 复制提示词<textarea ref={promptInput} readOnly value={mcpPrompt} rows={9}/></label>}
              </> : <form className="editor" onSubmit={event => {
                event.preventDefault()
                void proceed(async () => {
                  const result = await api<{token: string}>('/clients/' + item.id + '/token', 'PUT', {token:existingToken.trim()})
                  openToken(item.id, result.token)
                }, '已保存现有 Token')
              }}>
                <p>这是旧版创建的客户端。可从 AI 客户端复制原 Token 到这里，校验通过后即可再次查看。遗失时可重置。</p>
                <label>现有 Token<input required type="password" autoComplete="off" value={existingToken} onChange={event => setExistingToken(event.target.value)}/></label>
                <div className="buttons"><button disabled={busy}>保存现有 Token</button></div>
              </form>}
            </div>}
          </article>)}
          <h2 id="pending-approvals">待审批操作</h2>
          {!pendingApprovals.length && <p>暂无待审批请求。</p>}
          {pendingApprovals.map(item => <article className="panel item" key={item.task_id}>
            <div><strong>{clientName(item.client)} · {item.user}@{item.device}</strong><p><code>{item.command}</code> · {time(item.expires)} 到期</p></div>
            <div className="buttons">
              <button disabled={busy} onClick={() => action('/approvals/' + item.task_id,'POST',{decision:'approve'},'已允许此命令在当前授权周期内执行')}>本授权周期内允许</button>
              <button className="quiet danger" disabled={busy} onClick={() => action('/approvals/' + item.task_id,'POST',{decision:'deny'},'已拒绝本次命令')}>拒绝</button>
            </div>
          </article>)}
        </>}
        {state && tab === 'audit' && <>
          <div className="bar"><h2>操作记录</h2><input placeholder="筛选时间、设备、客户端、事件或结果" aria-label="筛选操作记录" value={auditFilter} onChange={event => setAuditFilter(event.target.value)}/></div>
          <div className="panel table-wrap"><table><thead><tr><th>时间</th><th>事件</th><th>客户端</th><th>设备</th><th>结果</th></tr></thead><tbody>
            {state.audit.filter(item => [time(item.time),item.event,clientName(item.client),item.device,item.result,statusLabels[item.result ?? '']].join(' ').toLowerCase().includes(auditFilter.toLowerCase())).map((item,index) =>
              <tr key={item.time + index}><td>{time(item.time)}</td><td>{item.event}{item.command && ' · ' + item.command}</td><td>{clientName(item.client)}</td><td>{item.device || '—'}</td><td>{item.task_id ?
                <button className="quiet" onClick={() => void proceed(async () => setTask(await api('/tasks/' + item.task_id)))}>{statusLabels[item.result ?? ''] || item.result || '详情'}</button> :
                statusLabels[item.result ?? ''] || item.result || '—'}</td></tr>)}
          </tbody></table></div>
          {task && <div className="panel editor"><div className="bar"><h3>执行结果</h3><button className="quiet" onClick={() => setTask(undefined)}>关闭</button></div><pre>{JSON.stringify(task,null,2)}</pre></div>}
        </>}
      </section>}
    </main>
  )
}

createRoot(document.getElementById('root')!).render(<App />)
