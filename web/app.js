// The desktop app's part of the dashboard. dashboard.js (from the helios CLI)
// draws the numbers; this adds what a window on your own computer can do:
// show each prompt as it happens, read the numbers again right after, set up
// tracking on the first start, and say what the app and the CLI are.
// Runs after dashboard.js, so load() is its.
const APP = { 'X-Helios-App': '1' }
const NAMES = { 'claude-code': 'Claude Code', cursor: 'Cursor', codex: 'Codex', amp: 'Amp', copilot: 'GitHub Copilot', opencode: 'OpenCode', antigravity: 'Antigravity', fx: 'fx', 'pi-durable': 'Pi Durable' }
// An agent counts as working for this long after its last event.
const WORKING_FOR = 3 * 60000
let lastEvent = null

function showNow() {
	const box = $('app-now')
	if (!lastEvent) return
	const working = Date.now() - lastEvent.at < WORKING_FOR
	const tool = esc(NAMES[lastEvent.tool] || lastEvent.tool || 'An agent')
	const where = lastEvent.project ? ` in <b>${esc(lastEvent.project)}</b>` : ''
	box.classList.toggle('working', working)
	$('now-text').innerHTML = working ? `<b>${tool}</b> is working${where}` : `Last seen: <b>${tool}</b>${where}`
	$('now-ago').textContent = ago(lastEvent.at)
}
setInterval(showNow, 15000)

// The first prompt on a computer with nothing counted yet takes the place of
// dashboard.js's "Nothing on this computer yet", which it puts back on each
// load until the time adds up.
const appOpened = Date.now()
let firstPrompt = ''
function showFirstPrompt() {
	const bar = $('no-data')
	if (!firstPrompt || (typeof data !== 'undefined' && data?.has_data)) return
	const html = `<span class="tick" aria-hidden="true">✓</span><span>${firstPrompt}</span>`
	if (bar.innerHTML !== html) bar.innerHTML = html
	bar.classList.add('done')
	if (bar.hidden) bar.hidden = false
}
new MutationObserver(showFirstPrompt).observe($('no-data'), { childList: true, attributes: true, attributeFilter: ['hidden'] })

// Each hook event arrives here within two seconds. The numbers are read
// again a moment later, once a few events have gathered.
let reread = 0
function follow() {
	const src = new EventSource('/app/live')
	src.onmessage = (e) => {
		try {
			lastEvent = JSON.parse(e.data)
		} catch {
			return
		}
		showNow()
		if (!firstPrompt && lastEvent.at > appOpened - WORKING_FOR) {
			const tool = esc(NAMES[lastEvent.tool] || lastEvent.tool || 'An agent')
			firstPrompt = lastEvent.project ? `Tracking <b>${esc(lastEvent.project)}</b> · ${tool}` : `Tracking ${tool}`
			showFirstPrompt()
		}
		clearTimeout(reread)
		reread = setTimeout(() => load(), 3000)
	}
}

// A number that changes glows for a moment, so new time is noticed.
for (const id of ['s-total', 's-today', 's-streak']) {
	let before = $(id).textContent
	new MutationObserver(() => {
		const now = $(id).textContent
		if (now === before) return
		if (before !== '-') {
			$(id).classList.remove('bump')
			void $(id).offsetWidth
			$(id).classList.add('bump')
		}
		before = now
	}).observe($(id), { childList: true, characterData: true, subtree: true })
}

function say(el, text, ok) {
	el.textContent = text
	el.className = 'msg ' + (ok ? 'ok' : 'bad')
	el.hidden = false
}

// setup runs `helios setup -yes`: it installs hooks in every tool it finds
// and keeps their logs from being deleted.
async function setup(button, msg) {
	button.disabled = true
	button.setAttribute('aria-busy', 'true')
	const label = button.textContent
	button.textContent = 'Setting up…'
	try {
		const res = await fetch('/app/setup', { method: 'POST', headers: APP })
		const body = await res.json()
		if (!body.ok) throw new Error(body.output.trim().split('\n').pop() || 'Setup failed')
		say(msg, 'Tracking on · send a prompt to see it here', true)
		return true
	} catch (e) {
		say(msg, e.message, false)
		return false
	} finally {
		button.disabled = false
		button.removeAttribute('aria-busy')
		button.textContent = label
	}
}

$('welcome-setup').addEventListener('click', async () => {
	if (await setup($('welcome-setup'), $('welcome-msg'))) setTimeout(() => ($('app-welcome').hidden = true, load()), 1800)
})
$('welcome-later').addEventListener('click', () => {
	sessionStorage.setItem('helios-welcome-later', '1')
	$('app-welcome').hidden = true
})

let info = null
async function about() {
	info = await (await fetch('/app/info', { cache: 'no-store' })).json()
	const rows = [['App', info.version], ['helios CLI', `${info.cli_version} · ${info.cli}`], ['Window', info.engine === 'browser' ? 'Your browser' : `Neutron ${info.engine} core`]]
	$('app-about').innerHTML = rows.map(([k, v]) => `<dt>${esc(k)}</dt><dd>${esc(v)}</dd>`).join('')
	return info
}

async function openDialog() {
	$('app-dialog').showModal()
	about()
	$('app-status').innerHTML = '<div class="item muted">Checking…</div>'
	const { rows } = await (await fetch('/app/status', { cache: 'no-store' })).json()
	$('app-status').innerHTML = rows.map(([k, v]) => `<div class="item"><b>${esc(k)}</b><span>${esc(v)}</span></div>`).join('') || '<div class="item muted">Nothing to report.</div>'
}
$('app-info').addEventListener('click', openDialog)
$('app-resetup').addEventListener('click', async () => {
	if (await setup($('app-resetup'), $('app-msg'))) openDialog()
})
$('app-browser').addEventListener('click', () => window.open(location.href, '_blank'))

about().then((i) => {
	$('app-welcome').hidden = i.tracking || !!sessionStorage.getItem('helios-welcome-later')
})
follow()
