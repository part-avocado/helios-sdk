// The app's Settings: what `helios` does from a terminal, for this computer.
// Each button asks the app to run the installed helios (actions.go) and
// shows what it said. One pane shows at a time, chosen by the address, as
// in the site's Settings. Runs after site.js and account.js.
const APP = { 'X-Helios-App': '1', 'content-type': 'application/json' }
const panes = [...document.querySelectorAll('.pane')]

function showPane() {
	const id = panes.some((p) => p.id === location.hash.slice(1)) ? location.hash.slice(1) : 'sync'
	for (const p of panes) p.hidden = p.id !== id
	for (const a of document.querySelectorAll('.side a')) {
		if (a.hash === '#' + id) a.setAttribute('aria-current', 'page')
		else a.removeAttribute('aria-current')
	}
	if (id === 'checks' && !checked) loadChecks()
}
addEventListener('hashchange', showPane)

function say(el, text, ok) {
	el.textContent = text
	el.className = 'msg ' + (ok ? 'ok' : 'bad')
	el.hidden = false
}

// ask puts a question in the site's confirm popup and answers whether it was agreed to.
function ask(title, text, action, danger = true) {
	const dialog = $('confirm-dialog')
	$('confirm-title').textContent = title
	$('confirm-text').textContent = text
	$('confirm-go').textContent = action
	$('confirm-go').className = 'btn small ' + (danger ? 'danger fill' : 'primary')
	$('confirm-dialog').querySelector('[value=no]').textContent = 'Cancel'
	dialog.returnValue = 'no'
	dialog.showModal()
	return new Promise((done) => dialog.addEventListener('close', () => done(dialog.returnValue === 'yes'), { once: true }))
}

// during keeps a button from being pressed again while helios runs.
async function during(button, work) {
	button.disabled = true
	button.setAttribute('aria-busy', 'true')
	try {
		return await work()
	} finally {
		button.disabled = false
		button.removeAttribute('aria-busy')
	}
}

async function post(path, body) {
	const res = await fetch(path, { method: 'POST', headers: APP, body: JSON.stringify(body || {}) })
	if (!res.ok) throw new Error((await res.text()).trim() || res.statusText)
	return res.status === 204 ? null : res.json()
}

// run has helios do an action and answers { ok, text, output }.
const run = (action, extra) => post('/app/run', { action, ...extra }).catch((e) => ({ ok: false, text: e.message }))

let info = null
async function load() {
	info = await (await fetch('/app/info', { cache: 'no-store' })).json()
	$('site-off').hidden = !!info.site || !$('login-wait').hidden
	$('site-on').hidden = !info.site
	if (info.site) {
		$('site-url').textContent = info.site.replace(/^https?:\/\//, '')
		$('last-sync').textContent = info.last_sync ? ago(info.last_sync) : 'Never'
		$('login-server').value = info.site
	}
	$('auto-sync').checked = info.auto_sync
	$('auto-update').checked = info.auto_update
	$('cli-version').textContent = info.cli_version
	const up = info.app_update || {}
	$('app-version').textContent = up.ready ? `${info.version} → ${up.ready}` : info.version
	$('app-update').hidden = !up.ready
	$('app-update').textContent = up.needs_you ? 'Install update' : 'Restart to update'
	if (up.updated_from && $('update-msg').hidden) say($('update-msg'), `Updated from ${up.updated_from} to ${info.version}`, true)
	const rows = [['App', info.version], ['helios', `${info.cli_version} · ${info.cli}`], ['Window', info.engine === 'browser' ? 'Your browser' : `Neutron ${info.engine} core`]]
	$('about-facts').innerHTML = rows.map(([k, v]) => `<div><dt>${esc(k)}</dt><dd>${esc(v)}</dd></div>`).join('')
}

// Checks: what `helios doctor` finds. The app fixes what it safely can by
// itself (actions.go, repair) and marks it; a fix that needs the person
// keeps a button. mode is 'again' to check and repair now, or 'ping'.
let checked = false
async function loadChecks(mode) {
	checked = true
	$('check-list').innerHTML = '<div class="item"><div class="grow"><span class="skeleton"></span></div></div>'
	try {
		const { checks } = await (await fetch('/app/checks' + (mode ? `?${mode}=1` : ''), { cache: 'no-store' })).json()
		$('check-list').innerHTML = checks.map((c) => `<div class="item level-${c.level}">
			<span class="mark" aria-label="${c.level === 'ok' ? 'OK' : c.level === 'fix' ? 'Needs fixing' : 'Note'}"></span>
			<div class="grow"><b>${esc(c.name)}</b><div class="sub">${esc([c.detail, c.hint].filter(Boolean).join(' · '))}</div></div>
			${c.fixed ? '<span class="tag fixed">Fixed</span>' : c.level === 'ok' ? '' : c.fix === 'login' ? '<a class="btn small" href="#sync">Connect</a>' : c.fix ? `<button class="btn small" type="button" data-fix="${esc(c.fix)}">Fix</button>` : ''}
		</div>`).join('') || '<div class="item"><div class="grow muted">Nothing to check.</div></div>'
	} catch (e) {
		$('check-list').innerHTML = `<div class="item"><div class="grow muted">${esc(e.message)}</div></div>`
	}
}
$('check-again').addEventListener('click', (e) => during(e.currentTarget, () => loadChecks('again')))
$('check-ping').addEventListener('click', (e) => during(e.currentTarget, () => loadChecks('ping')))
$('check-list').addEventListener('click', async (e) => {
	const b = e.target.closest('[data-fix]')
	if (!b) return
	const r = await during(b, () => run(b.dataset.fix))
	say($('check-msg'), r.ok ? 'Fixed' : r.text || 'Failed', r.ok)
	loadChecks('again')
})

// Buttons that run one action and say how it went.
document.addEventListener('click', async (e) => {
	const b = e.target.closest('[data-run]')
	if (!b) return
	const action = b.dataset.run
	const r = await during(b, () => run(action))
	if (action === 'calibrate' && r.ok) return Object.assign($('calibrate'), { textContent: r.output, hidden: false })
	const msg = b.closest('.pane').querySelector('.msg')
	say(msg, r.ok && r.file ? `Saved to ${r.file}` : r.ok && action === 'setup' ? 'Set up' : r.text || (r.ok ? 'Done' : 'Failed'), r.ok)
	load()
	if (checked) loadChecks('again')
})

async function toggle(box, name) {
	const r = await during(box, () => run(`${name}-${box.checked ? 'on' : 'off'}`))
	if (!r.ok) {
		box.checked = !box.checked
		say(box.closest('.pane').querySelector('.msg'), r.text || 'Failed', false)
	}
}
// Puts the app's update in: restarts into it, or asks the OS when it must.
$('app-update').addEventListener('click', async (e) => {
	const r = await during(e.currentTarget, () => run('app-update'))
	say($('update-msg'), r.text || (r.ok ? 'Restarting…' : 'Failed'), r.ok)
})
$('auto-sync').addEventListener('change', (e) => toggle(e.currentTarget, 'auto-sync'))
$('auto-update').addEventListener('change', (e) => toggle(e.currentTarget, 'auto-update'))

// Connecting this computer: `helios login` shows a code, opens the site,
// and waits for it to be allowed there.
let loginURL = ''
function waiting(on) {
	$('login-wait').hidden = !on
	$('site-off').hidden = on || !!info?.site
	$('site-on').hidden = on || !info?.site
}
async function follow() {
	const s = await (await fetch('/app/login', { cache: 'no-store' })).json()
	if (s.state === 'waiting') {
		if (!loginURL) (loginURL = s.url || '-'), ($('login-code').textContent = s.code), waiting(true)
		return setTimeout(follow, 2000)
	}
	waiting(false)
	if (!loginURL) return
	loginURL = ''
	say($('sync-msg'), s.text || (s.state === 'done' ? 'Connected' : 'Not connected'), s.state === 'done')
	load()
}
$('login-form').addEventListener('submit', async (e) => {
	e.preventDefault()
	$('sync-msg').hidden = true
	const s = await during(e.target.querySelector('button'), () => post('/app/login', { server: $('login-server').value.trim() })).catch((err) => ({ state: 'failed', text: err.message }))
	if (s.state !== 'waiting') return say($('sync-msg'), s.text || 'Not connected', false)
	loginURL = s.url || '-'
	$('login-code').textContent = s.code
	waiting(true)
	follow()
})
$('login-open').addEventListener('click', () => loginURL !== '-' && post('/app/open', { url: loginURL }).catch(() => {}))
$('login-cancel').addEventListener('click', () => ((loginURL = ''), fetch('/app/login', { method: 'DELETE', headers: APP })))
$('site-change').addEventListener('click', () => {
	$('site-off').hidden = false
	$('login-server').focus()
})
$('sync-force').addEventListener('click', async (e) => {
	const button = e.currentTarget // gone from the event once it is awaited
	if (!(await ask('Resend all?', "Replaces this computer's records on the site with the past year's.", 'Resend', false))) return
	const r = await during(button, () => run('sync-force'))
	say($('sync-msg'), r.text || (r.ok ? 'Sent' : 'Failed'), r.ok)
	load()
})
for (const b of document.querySelectorAll('[data-site]')) b.addEventListener('click', () => post('/app/open', { url: info.site + b.dataset.site }).catch(() => {}))

$('remove-hooks').addEventListener('click', async (e) => {
	const button = e.currentTarget // gone from the event once it is awaited
	if (!(await ask('Stop tracking?', 'Removes hooks and plugins from your coding tools.', 'Stop tracking'))) return
	const r = await during(button, () => run('remove-hooks'))
	say($('check-msg'), r.ok ? 'Tracking stopped' : r.text || 'Failed', r.ok)
	loadChecks('again')
})

$('report-form').addEventListener('submit', async (e) => {
	e.preventDefault()
	const r = await during(e.target.querySelector('button'), () => run('report', { message: $('report-text').value.trim() }))
	say($('report-msg'), r.text || (r.ok ? 'Sent' : 'Failed'), r.ok)
	if (r.ok) $('report-text').value = ''
})

$('open-browser').addEventListener('click', () => post('/app/open', { url: location.origin + '/app.html' }).catch(() => {}))
$('uninstall').addEventListener('click', async (e) => {
	const button = e.currentTarget // gone from the event once it is awaited
	const all = $('uninstall-data').checked
	if (!(await ask('Uninstall helios?', all ? "Removes hooks, plugins, and helios, and deletes this computer's records." : 'Removes hooks, plugins, and helios.', 'Uninstall'))) return
	const r = await during(button, () => run(all ? 'uninstall-delete' : 'uninstall'))
	say($('uninstall-msg'), r.ok ? 'Uninstalled. Remove the app as you would any other.' : r.text || 'Failed', r.ok)
})

load().then(() => {
	showPane()
	follow()
}).finally(ready)
