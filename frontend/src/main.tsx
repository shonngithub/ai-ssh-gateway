import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { createRoot } from 'react-dom/client'
import { messages } from './i18n'
import type { Lang } from './i18n'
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
interface Snapshot { version: string; devices: Device[]; clients: Client[]; audit: Audit[]; approvals?: Approval[] }
interface WireReply { status: number; body: string }

const desktop = location.hostname === 'wails.localhost'
const blankDevice: Device = {
  alias: '', name: '', host: '', port: 22, user: '', platform: 'linux', note: '',
  fingerprint: '', enabled: true, require_approval: false,
}

async function native(method: string, ...args: unknown[]) {
  const runtime = '/wails/runtime.js'
  const { Call } = await import(/* @vite-ignore */ runtime)
  return Call.ByName('main.DesktopGateway.' + method, ...args)
}

function App() {
  const [lang, setLang] = useState<Lang>(() => {
    const saved = localStorage.getItem('asg.lang')
    if (saved === 'zh' || saved === 'en') return saved
    return navigator.language.toLowerCase().startsWith('zh') ? 'zh' : 'en'
  })
  const t = messages[lang]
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

  useEffect(() => {
    document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en'
  }, [lang])

  function switchLang(next: Lang) {
    setLang(next)
    localStorage.setItem('asg.lang', next)
  }

  const localize = (message: string) => (lang === 'en' && t.errors[message]) || message
  const statusLabels = t.status
  const time = (value?: string) => value ? new Date(value).toLocaleString(lang === 'zh' ? 'zh-CN' : 'en-US', {hour12: false}) : '—'
  const rich = (parts: string[]) => parts.map((part, index) => index % 2 === 1 ? <code key={index}>{part}</code> : part)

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
    if (response.status === 401) throw new Error(messages.zh.adminTokenInvalid)
    let value
    try { value = JSON.parse(response.body) } catch { throw new Error(messages.zh.badResponse) }
    if (response.status >= 400) throw new Error(value.error || messages.zh.operationFailed)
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
      setNotice(t.tokenCopied)
    } catch {
      tokenInput.current?.focus()
      tokenInput.current?.select()
      setNotice(t.tokenSelectHint)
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
    }, t.deviceSaved)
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
    }, t.clientSaved)
  }

  const deviceFormBody = device && <>
    <div className="fields">
      <label>{t.deviceAlias}<input required readOnly={editingDevice} pattern="[a-z0-9][a-z0-9_\-]{0,47}" maxLength={48} aria-describedby="device-alias-help" value={device.alias} placeholder="nas" onChange={event => setDevice({...device, alias:event.target.value})}/>
        <small id="device-alias-help">{t.deviceAliasHelpA}<code>device</code>{t.deviceAliasHelpB}</small></label>
      <label>{t.deviceHost}<input required value={device.host} onChange={event => {setDevice({...device, host:event.target.value}); setCandidate('')}}/></label>
      <label>{t.devicePort}<input type="number" min="1" max="65535" required value={device.port} onChange={event => {setDevice({...device, port:Number(event.target.value)}); setCandidate('')}}/></label>
      <label>{t.deviceUser}<input required value={device.user} autoComplete="off" onChange={event => setDevice({...device, user:event.target.value})}/></label>
      <label>{t.devicePlatform}<select value={device.platform} onChange={event => setDevice({...device, platform:event.target.value})}>{['linux','dsm','openwrt','wsl','windows'].map(platform => <option key={platform}>{platform}</option>)}</select></label>
    </div>
    <label>{t.deviceFingerprint}<input required value={device.fingerprint} placeholder="SHA256:…" onChange={event => setDevice({...device, fingerprint:event.target.value})}/></label>
    <div className="buttons"><button type="button" className="quiet" disabled={busy || !device.host} onClick={() =>
      void proceed(async () => {
        const result = await api<{fingerprint:string}>('/host-key','POST', {host:device.host, port:device.port})
        setCandidate(result.fingerprint)
      })}>{t.fetchFingerprint}</button></div>
    {candidate && <div className="notice"><code>{candidate}</code><p>{t.fingerprintHint}</p>
      <button type="button" onClick={() => { if (confirm(t.fingerprintConfirm)) {setDevice({...device,fingerprint:candidate}); setCandidate('')} }}>{t.useFingerprint}</button></div>}
    <label>{t.credentialType}<select value={privateKeyMode ? 'key' : 'password'} onChange={event => setPrivateKeyMode(event.target.value === 'key')}><option value="password">{t.passwordType}</option><option value="key">{t.keyType}</option></select></label>
    {privateKeyMode ? <>
      <label>{t.sshKey}<textarea value={privateKey} onChange={event => setPrivateKey(event.target.value)} spellCheck={false} autoComplete="off"/></label>
      <label>{t.keyPassphrase}<input type="password" autoComplete="new-password" value={passphrase} onChange={event => setPassphrase(event.target.value)}/></label>
    </> : <label>{t.sshPassword}<input type="password" autoComplete="new-password" value={password} onChange={event => setPassword(event.target.value)}/></label>}
    {editingDevice && <small>{t.keepSecret}</small>}
    <label>{t.note}<input value={device.note} onChange={event => setDevice({...device, note:event.target.value})}/></label>
    <label className="check"><input type="checkbox" checked={device.enabled} onChange={event => setDevice({...device, enabled:event.target.checked})}/> {t.enableDevice}</label>
    <label className="check"><input type="checkbox" checked={device.require_approval} onChange={event => setDevice({...device, require_approval:event.target.checked})}/> {t.requireApproval}</label>
    {draftTestError && <p className="error" role="alert">{localize(draftTestError)}</p>}
    <div className="buttons"><button disabled={busy}>{t.saveDevice}</button>
      <button type="button" className="quiet" disabled={busy} onClick={event => testDraft(device, event.currentTarget.form)}>{t.testConnection}</button>
      <button type="button" className="quiet" disabled={busy} onClick={() => {setDevice(undefined);setPassword('');setPrivateKey('');setPassphrase('')}}>{t.cancel}</button></div>
  </>

  const clientFields = client && state && <>
    <label>{t.clientName}<input required value={client.name} onChange={event => setClient({...client,name:event.target.value})}/></label>
    <fieldset><legend>{t.allowedServers}</legend>{state.devices.map(item =>
      <label className="check" key={item.alias}><input type="checkbox" checked={client.devices.includes(item.alias)} onChange={event => setClient({...client,devices:event.target.checked ? [...client.devices,item.alias] : client.devices.filter(alias => alias !== item.alias)})}/> {item.alias}</label>)}</fieldset>
    <label className="check"><input type="checkbox" checked={client.enabled} onChange={event => setClient({...client,enabled:event.target.checked})}/> {t.enableClient}</label>
  </>

  const clientName = (id?: string) => state?.clients.find(item => item.id === id)?.name ?? id ?? '—'
  const mcpURL = desktop ? 'http://127.0.0.1:18822/mcp' : location.origin + '/mcp'
  const mcpPrompt = t.mcpPrompt(mcpURL, token)

  async function copyMcpPrompt() {
    try {
      await navigator.clipboard.writeText(mcpPrompt)
      setNotice(t.promptCopied)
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
      {approvalAlert && pendingApprovals.length > 0 && <aside className="approval-toast" aria-label={t.toastAria}>
        <p role="status">{t.pendingNotice(pendingApprovals.length)}</p>
        <div className="buttons">
          <button onClick={() => {
            setTab('clients')
            setApprovalAlert(false)
            requestAnimationFrame(() => document.getElementById('pending-approvals')?.scrollIntoView())
          }}>{t.pendingView}</button>
          <button className="quiet" onClick={() => setApprovalAlert(false)}>{t.pendingDismiss}</button>
        </div>
      </aside>}
      <dialog ref={connectionDialog} className="connection-dialog" aria-labelledby="connection-title" onClose={() => setTestedDevice(undefined)}>
        <h2 id="connection-title">{t.connectionTitle}</h2>
        {testedDevice && <p><strong>{testedDevice.alias}</strong>{t.connectionVerified}</p>}
        <form method="dialog"><button autoFocus>{t.ok}</button></form>
      </dialog>
      <header>
        <div className="mark" aria-hidden="true" />
        <span>AI SSH Gateway Lite</span>
        {state && <span className="app-version">v{state.version}</span>}
        <div className="lang-switch" role="group" aria-label="Language / 语言">
          <button className={lang === 'zh' ? '' : 'quiet'} onClick={() => switchLang('zh')}>中文</button>
          <button className={lang === 'en' ? '' : 'quiet'} onClick={() => switchLang('en')}>English</button>
        </div>
        {desktop && <button className="quiet" onClick={() => void native('HideToTray')}>{t.hideToTray}</button>}
        {!desktop && adminToken && <button className="quiet" onClick={() => {
          setAdminToken(''); setState(undefined); setApprovalItems(undefined); setApprovalAlert(false); openToken('', ''); setTask(undefined); setProblem(''); setNotice('')
        }}>{t.exitAdmin}</button>}
      </header>
      {!desktop && !adminToken ? <section>
        <h1>{t.loginTitle}</h1>
        <form className="panel editor" onSubmit={event => {
          event.preventDefault()
          void proceed(async () => {
            setState(await api<Snapshot>('/state', 'GET', undefined, loginToken.trim()))
            setAdminToken(loginToken.trim())
            setLoginToken('')
          })
        }}>
          <label>{t.adminToken}<input type="password" autoComplete="off" required value={loginToken} onChange={event => setLoginToken(event.target.value)} /></label>
          <button disabled={busy}>{t.signIn}</button>
          {problem && <p className="error" role="alert">{localize(problem)}</p>}
        </form>
      </section> : <section>
        <h1>{t.gatewayTitle}</h1>
        <p className="description">MCP <code>{mcpURL}</code></p>
        <nav aria-label={t.adminNav}>
          {[['clients',t.navClients],['devices',t.navDevices],['audit',t.navAudit]].map(([id,label]) =>
            <button className={tab === id ? '' : 'quiet'} key={id} onClick={() => {setTab(id); setProblem(''); setNotice('')}}>{label}</button>)}
        </nav>
        {problem && <p className="error" role="alert">{localize(problem)}</p>}
        {notice && <p role="status">{notice}</p>}
        {!state && !problem && <p>{t.loading}</p>}
        {state && tab === 'devices' && <>
          <div className="bar"><h2>{t.serversTitle}</h2><button onClick={() => editDevice()}>{t.addServer}</button></div>
          {device && !editingDevice && <form className="panel editor" onSubmit={saveDevice}>
            {deviceFormBody}
          </form>}
          {state.devices.length === 0 && <p>{t.noServers}</p>}
          {state.devices.map(item => <article className="panel item" key={item.alias}>
            <div><strong>{item.alias}</strong> <span>{item.enabled ? t.enabled : t.disabled}</span><p>{item.user}@{item.host}:{item.port}</p></div>
            <div className="buttons">
              <button className="quiet" onClick={() => editDevice(item)}>{t.edit}</button>
              <button className="quiet" disabled={busy} onClick={() => testConnection(item)}>{t.testConnection}</button>
              <button className="quiet danger" disabled={busy} onClick={() => {if (confirm(t.deleteDeviceConfirm)) action('/devices/' + item.alias,'DELETE',undefined,t.deviceDeleted)}}>{t.delete}</button>
            </div>
            {device && editingDevice && device.alias === item.alias && <form className="item-expand editor" onSubmit={saveDevice}>
              {deviceFormBody}
            </form>}
          </article>)}
        </>}
        {state && tab === 'clients' && <>
          <div className="bar"><h2>{t.clientsTitle}</h2><button onClick={() => setClient({name:'', devices:[], enabled:true})}>{t.addClient}</button></div>
          <details className="panel mcp-guide" open={state.clients.length === 0 || undefined}>
            <summary>{t.mcpGuide}</summary>
            <ol>
              <li>{t.guideStep1}</li>
              <li>{rich(t.guideStep2(mcpURL))}</li>
              <li>{rich(t.guideStep3)}</li>
            </ol>
            <p>{rich(t.guideStdio)}</p>
            <p>{t.guideTokenValidity}</p>
          </details>
          {client && !client.id && <form className="panel editor" onSubmit={saveClient}>
            {clientFields}
            <div className="buttons"><button disabled={busy}>{t.saveClient}</button><button type="button" className="quiet" onClick={() => setClient(undefined)}>{t.cancel}</button></div>
          </form>}
          {state.clients.length === 0 && <p>{t.noClients}</p>}
          {state.clients.map(item => <article className="panel item" key={item.id}>
            <div><strong>{item.name}</strong> <span>{item.enabled ? statusLabels[item.authorization.status] : t.disabled}</span>
              <p>{item.devices.join(lang === 'zh' ? '、' : ', ') || t.noDevices} {item.authorization.status === 'AUTHORIZED' && t.remaining(item.authorization.remaining_seconds)}</p></div>
            <div className="buttons">
              <button disabled={!item.enabled || !item.devices.some(allowedDevice)} onClick={() => setGrant({id:item.id,minutes:5,devices:item.devices.filter(allowedDevice)})}>{t.grant}</button>
              <button className="quiet danger" disabled={busy || item.authorization.status !== 'AUTHORIZED'} onClick={() => action('/grants/' + item.id,'DELETE',undefined,t.revoked)}>{t.revoke}</button>
              <button className="quiet" onClick={() => setClient(item)}>{t.edit}</button>
              <button className="quiet" disabled={busy} onClick={() => {
                if (tokenOwner === item.id) {openToken('', '');return}
                void proceed(async () => {
                  const result = await api<{token: string}>('/clients/' + item.id + '/token', 'POST')
                  openToken(item.id, result.token)
                })
              }}>{tokenOwner === item.id ? t.hideToken : t.viewToken}</button>
              <button className="quiet" disabled={busy} onClick={() => {
                if (!confirm(t.resetConfirm)) return
                void proceed(async () => {
                  const result = await api<{token:string}>('/clients/' + item.id + '/rotate','POST')
                  openToken(item.id, result.token)
                  setState(await api<Snapshot>('/state'))
                }, t.tokenReset)
              }}>{t.resetToken}</button>
              <button className="quiet danger" disabled={busy} onClick={() => {if (confirm(t.deleteClientConfirm)) {
                if (tokenOwner === item.id) openToken('', '')
                action('/clients/' + item.id,'DELETE',undefined,t.clientDeleted)
              }}}>{t.delete}</button>
            </div>
            {grant && grant.id === item.id && <form className="item-expand editor" onSubmit={event => {
              event.preventDefault()
              const current = state.clients.find(entry => entry.id === grant.id)
              if (current?.authorization.status === 'AUTHORIZED' && !confirm(t.grantReplaceConfirm)) return
              void proceed(async () => {
                await api('/grants/' + grant.id, 'PUT', {minutes:grant.minutes,devices:grant.devices})
                setGrant(undefined)
                setState(await api<Snapshot>('/state'))
              }, t.grantStarted)
            }}>
              <label>{t.grantDuration}<select value={grant.minutes} onChange={event => setGrant({...grant,minutes:Number(event.target.value)})}>{[1,5,10,30].map(minutes => <option value={minutes} key={minutes}>{t.minutes(minutes)}</option>)}</select></label>
              <fieldset><legend>{t.grantDevices}</legend>{state.clients.find(entry => entry.id === grant.id)?.devices.filter(allowedDevice).map(alias =>
                <label className="check" key={alias}><input type="checkbox" checked={grant.devices.includes(alias)} onChange={event => setGrant({...grant,devices:event.target.checked ? [...grant.devices,alias] : grant.devices.filter(entry => entry !== alias)})}/> {alias}</label>)}</fieldset>
              <div className="buttons"><button disabled={busy || grant.devices.length === 0}>{t.startGrant}</button><button type="button" className="quiet" onClick={() => setGrant(undefined)}>{t.cancel}</button></div>
            </form>}
            {client && client.id === item.id && <form className="item-expand editor" onSubmit={saveClient}>
              {clientFields}
              <div className="buttons"><button disabled={busy}>{t.saveClient}</button><button type="button" className="quiet" onClick={() => setClient(undefined)}>{t.cancel}</button></div>
            </form>}
            {tokenOwner === item.id && <div className="item-expand editor">
              {token ? <>
                <label>{t.clientToken}<input ref={tokenInput} readOnly value={token} onFocus={event => event.target.select()}/></label>
                <div className="buttons">
                  <button onClick={() => void copyClientToken()}>{t.copyToken}</button>
                  <button className="quiet" onClick={() => void copyMcpPrompt()}>{t.generatePrompt}</button>
                </div>
                {showPrompt && <label>{t.promptLabel}<textarea ref={promptInput} readOnly value={mcpPrompt} rows={9}/></label>}
              </> : <form className="editor" onSubmit={event => {
                event.preventDefault()
                void proceed(async () => {
                  const result = await api<{token: string}>('/clients/' + item.id + '/token', 'PUT', {token:existingToken.trim()})
                  openToken(item.id, result.token)
                }, t.existingTokenSaved)
              }}>
                <p>{t.legacyToken}</p>
                <label>{t.existingToken}<input required type="password" autoComplete="off" value={existingToken} onChange={event => setExistingToken(event.target.value)}/></label>
                <div className="buttons"><button disabled={busy}>{t.saveExistingToken}</button></div>
              </form>}
            </div>}
          </article>)}
          <h2 id="pending-approvals">{t.approvalsTitle}</h2>
          {!pendingApprovals.length && <p>{t.noApprovals}</p>}
          {pendingApprovals.map(item => <article className="panel item" key={item.task_id}>
            <div><strong>{clientName(item.client)} · {item.user}@{item.device}</strong><p><code>{item.command}</code> · {t.expiresAt(time(item.expires))}</p></div>
            <div className="buttons">
              <button disabled={busy} onClick={() => action('/approvals/' + item.task_id,'POST',{decision:'approve'},t.commandAllowed)}>{t.allowCommand}</button>
              <button className="quiet danger" disabled={busy} onClick={() => action('/approvals/' + item.task_id,'POST',{decision:'deny'},t.commandDenied)}>{t.deny}</button>
            </div>
          </article>)}
        </>}
        {state && tab === 'audit' && <>
          <div className="bar"><h2>{t.auditTitle}</h2><input placeholder={t.auditFilter} aria-label={t.auditFilter} value={auditFilter} onChange={event => setAuditFilter(event.target.value)}/></div>
          <div className="panel table-wrap"><table><thead><tr><th>{t.colTime}</th><th>{t.colEvent}</th><th>{t.colClient}</th><th>{t.colDevice}</th><th>{t.colResult}</th></tr></thead><tbody>
            {state.audit.filter(item => [time(item.time),item.event,clientName(item.client),item.device,item.result,statusLabels[item.result ?? '']].join(' ').toLowerCase().includes(auditFilter.toLowerCase())).map((item,index) =>
              <tr key={item.time + index}><td>{time(item.time)}</td><td>{item.event}{item.command && ' · ' + item.command}</td><td>{clientName(item.client)}</td><td>{item.device || '—'}</td><td>{item.task_id ?
                <button className="quiet" onClick={() => void proceed(async () => setTask(await api('/tasks/' + item.task_id)))}>{statusLabels[item.result ?? ''] || item.result || t.details}</button> :
                statusLabels[item.result ?? ''] || item.result || '—'}</td></tr>)}
          </tbody></table></div>
          {task && <div className="panel editor"><div className="bar"><h3>{t.taskResult}</h3><button className="quiet" onClick={() => setTask(undefined)}>{t.close}</button></div><pre>{JSON.stringify(task,null,2)}</pre></div>}
        </>}
      </section>}
    </main>
  )
}

createRoot(document.getElementById('root')!).render(<App />)
