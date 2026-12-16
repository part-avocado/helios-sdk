// Links that leave the app's own pages open in the default browser, as they
// would from any other app. Followed in the window, they would take its only
// page with them: the window has no address bar or back button. On every
// page the app serves; runs after the page's own click handlers, so a link
// a page handles itself (such as Report a problem with a site) stays its.
{
	const PAGES = ['/', '/app.html', '/dashboard.html', '/projects.html', '/settings.html']
	const follow = (e) => {
		if (e.defaultPrevented || (e.type === 'auxclick' && e.button !== 1)) return
		const a = e.target.closest?.('a[href]')
		if (!a || a.hasAttribute('download')) return
		const url = new URL(a.href, location.href)
		if (url.origin === location.origin && PAGES.includes(url.pathname) && !e.metaKey && !e.ctrlKey && !e.shiftKey && e.type === 'click') return
		if (!/^https?:$/.test(url.protocol)) return
		e.preventDefault()
		// The app opens it, or the connected site's page for a page of the
		// site's own, and nothing else; see /app/open.
		fetch('/app/open', { method: 'POST', headers: { 'X-Helios-App': '1', 'content-type': 'application/json' }, body: JSON.stringify({ url: url.href }) }).catch(() => {})
	}
	addEventListener('click', follow)
	addEventListener('auxclick', follow)
}
