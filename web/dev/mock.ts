// Dev only: a stand-in for ZimaOS and IceDash's backend, so `npm run dev` shows
// the desktop on a PC without a box: `make preview`, or `npm run mock` in web/.
// The answers copy the shapes measured on a ZimaCube with ZimaOS 1.8.0
// (docs/HOST-NOTES.md). Never part of a build.
import type { Plugin } from 'vite'

const enc = (o: object) => Buffer.from(JSON.stringify(o)).toString('base64url')
const fakeToken = `${enc({ alg: 'ES256' })}.${enc({ username: 'Hira', role: 'admin', id: 1, iss: 'zimaos' })}.mock`

// Apps point at the real box, so app windows show the real apps when this PC
// is on the same network. ICEDASH_PREVIEW_HOST changes it.
const BOX = process.env.ICEDASH_PREVIEW_HOST ?? '192.168.68.17'

const icon = (id: string) => `https://icestore.hsinghhira.me/apps/com.icestore.${id}/assets/icon.png`
const appgrid = [
  ['ente-garage', 'Ente - Garage S3', '6600', 'running', icon('ente-garage')],
  ['homeassistant', 'Home Assistant', '8123', 'running', 'https://cdn.jsdelivr.net/gh/IceWhaleTech/CasaOS-AppStore@gh-pages/apps/org.icewhale.homeassistant/assets/icon.svg'],
  ['yuvomi', 'Yuvomi', '6161', 'running', icon('yuvomi')],
  ['appflowy', 'AppFlowy', '6101', 'running', icon('appflowy')],
  ['gitsave', 'GitSave', '6181', 'exited', icon('gitsave')],
  ['pocket-id', 'Pocket ID', '6157', 'running', icon('pocket-id')],
  ['isponsorblocktv', 'iSponsorBlockTV', '6129', 'restarting', icon('isponsorblocktv')],
  ['cloudflared', 'Cloudflared', '14333', 'running', 'https://cdn.jsdelivr.net/gh/IceWhaleTech/CasaOS-AppStore@gh-pages/apps/org.icewhale.cloudflared/assets/icon.svg'],
  ['doory-art', 'Doory Art', '6143', 'running', icon('doory-art')],
].map(([name, title, port, status, ic]) => ({
  app_type: 'v2app', name, port, status, icon: ic, index: '/', scheme: 'http', hostname: BOX, title: { custom: title, en_US: title },
}))
appgrid.push({ app_type: 'container', name: 'c68ca986fe10', status: 'running', title: { en_US: 'baby-schedule' } } as never)

function history() {
  const now = Date.now()
  return Array.from({ length: 30 }, (_, i) => ({
    time: new Date(now - (29 - i) * 2000).toISOString(),
    down: 1.5e6 + Math.sin(i / 3) * 9e5 + Math.random() * 6e5 + i * 6e4,
    up: 2.5e5 + Math.random() * 1.4e5,
  }))
}

const routes: Record<string, () => unknown> = {
  'GET /v2/icedash/health': () => ({ version: '0.1.0', arch: 'amd64', started: new Date().toISOString() }),
  'GET /v2/icedash/system': () => {
    const h = history()
    return { down: h.at(-1)!.down, up: h.at(-1)!.up, history: h, interfaces: ['wlan0'], uptime_sec: 960193, device: 'ZimaCube' }
  },
  'GET /v2/icedash/notifications': () => ({
    items: [
      {
        id: 4, time: new Date(Date.now() - 2 * 60000).toISOString(), kind: 'app_installed', app: 'yuvomi',
        title: 'Yuvomi is ready', body: 'Yuvomi is installed and starting.', action: { label: 'Open', kind: 'open_app' }, read: false,
      },
      {
        id: 3, time: new Date(Date.now() - 50 * 60000).toISOString(), kind: 'app_stopped', app: 'gitsave',
        title: 'GitSave stopped', body: 'GitSave isn’t running now. Start it from its menu, or look at its logs to see why.',
        action: { label: 'Start', kind: 'start_app' }, read: true,
      },
      {
        id: 2, time: new Date(Date.now() - 4 * 60000).toISOString(), kind: 'update_available', version: 'v0.2.0',
        title: 'Update available', body: 'IceDash v0.2.0 is ready to install.', action: { label: 'Update now', kind: 'update' }, read: false,
      },
      { id: 1, time: new Date(Date.now() - 26 * 3600000).toISOString(), kind: 'updated', version: 'v0.1.0', title: 'Updated', body: '', read: true },
    ],
    unread: 2,
  }),
  'GET /v2/icedash/update': () => ({
    current: '0.1.0', latest: 'v0.2.0', notes: 'The desktop from mock-up 1: apps, dock, widgets and search.',
    state: 'available', checked_at: new Date(Date.now() - 6 * 60000).toISOString(), steps: [],
  }),
  'GET /v2/icedash/settings': () => ({ auto_check: true }),
  'GET /v2/app_management/web/appgrid': () => ({ data: appgrid, message: 'This data is for internal use ONLY' }),
  'GET /v1/sys/utilization': () => ({
    success: 200,
    data: {
      cpu: { percent: 14 + Math.random() * 8, num: 4, temperature: 49 },
      mem: { total: 16644636672, used: 3379572736, available: 12595781632, usedPercent: 20.3 },
      sys_disk: { size: 238030327808, used: 140109729792, avail: 97903820800, health: true },
    },
  }),
  'GET /v1/users/current/custom/system': () => ({ success: 200, data: { lang: 'en_US' } }),
  'GET /v2/app_management/appstore': () => ({ data: [{ id: 0, url: 'https://cdn.jsdelivr.net/gh/IceWhaleTech/CasaOS-AppStore@gh-pages/store/main.zip' }] }),
}

// ---- Phase 2 ----
const SITE = 'https://icestore.hsinghhira.me'
let indexCache: unknown = null
async function catalog() {
  if (!indexCache) {
    // ICEDASH_MOCK_INDEX: a local index.json instead (say, from a test build of the IceStore site)
    const local = process.env.ICEDASH_MOCK_INDEX
    const raw = local ? (await import('node:fs')).readFileSync(local, 'utf8') : await (await fetch(`${SITE}/index.json`)).text()
    const idx = JSON.parse(raw) as { apps: Record<string, string>[]; updated_at: string }
    for (const a of idx.apps) {
      a.name = a.id!.replace('com.icestore.', '')
      for (const k of ['icon', 'thumbnail', 'meta_url', 'compose_url']) if (a[k]?.startsWith('/')) a[k] = SITE + a[k]
    }
    indexCache = { updated_at: idx.updated_at, fetched_at: new Date().toISOString(), apps: idx.apps }
  }
  return indexCache
}

// Night updates: GitSave has 1.5.0 held after a broken night, Pocket ID
// updates tonight, AppFlowy keeps 0.19.1 to go back to.
const appInfo: Record<string, unknown>[] = [
  { name: 'gitsave', store_id: 'com.icestore.gitsave', icestore: true, version: '1.4.0', latest: '1.5.0', update: true, first_launch: false, auto: true, held: '1.5.0', held_by: 'night' },
  { name: 'pocket-id', store_id: 'com.icestore.pocket-id', icestore: true, version: 'v2.19.1', latest: 'v2.20.0', update: true, first_launch: false, auto: true },
  { name: 'yuvomi', store_id: 'com.icestore.yuvomi', icestore: true, version: '2.79.0', latest: '2.79.0', update: false, first_launch: true, night_skip: 'stopped' },
  { name: 'appflowy', store_id: 'com.icestore.appflowy', icestore: true, version: '0.19.2', latest: '0.19.2', update: false, first_launch: false, back: '0.19.1' },
  { name: 'homeassistant', store_id: 'org.icewhale.homeassistant', icestore: false, version: '2026.5.4', update: false, first_launch: false },
]

// WatchYourLAN: host network, no ports, asks for interfaces (2026-11-20).
const NICS = [
  { name: 'eth1', addr: '192.168.68.21' },
  { name: 'eth2', addr: '10.0.0.4' },
  { name: 'eth3', addr: '192.168.68.17', default: true },
]
const hostNetSetup = (id: string) => ({
  app: { id, name: 'watchyourlan', title: 'WatchYourLAN', category: 'Networking', version: '2.1.4', icon: `${SITE}/apps/com.icestore.watchyourlan/assets/icon.png` },
  installed: false,
  name: 'watchyourlan',
  address: 'http://192.168.68.17:6121',
  data: '/DATA/AppData/watchyourlan',
  access: { privileged: false, docker_socket: false, host_network: true },
  ports: [],
  folders: [{ service: 'watchyourlan', source: '/DATA/AppData/$AppID', target: '/data/WatchYourLAN', description: 'The app’s SQLite database, settings file and scan history.' }],
  inputs: [
    { service: 'watchyourlan', key: 'TZ', value: '$TZ', description: 'Your time zone. ZimaOS fills this in for you.', required: false, main: false, secret: false },
    { service: 'watchyourlan', key: 'IFACES', value: 'eth3', fill: 'auto', interfaces: NICS, description: 'The network interface to scan, like eth0 or enp3s0. List more than one with a space between them. It must be a real interface name on this server.', required: false, main: true, secret: false },
    { service: 'watchyourlan', key: 'PORT', value: '6121', description: 'The port the web UI uses. Keep it at 6121.', required: false, main: false, secret: false },
  ],
})

const setupView = (id: string) => (id.includes('watchyourlan') ? hostNetSetup(id) : {
  app: { id, name: 'documenso', title: 'Documenso', category: 'Productivity', version: 'v2.21.1', icon: `${SITE}/apps/com.icestore.documenso/assets/icon.png` },
  installed: false,
  name: 'documenso',
  address: 'http://192.168.68.17:6142',
  data: '/DATA/AppData/documenso',
  access: { privileged: true, docker_socket: false, host_network: false },
  ports: [{ service: 'documenso', target: '8080', published: id.endsWith('.clash') ? '6101' : '6142', protocol: 'tcp', description: 'Documenso web app' }],
  folders: [
    { service: 'documenso', source: '/DATA/AppData/$AppID/data', target: '/data', description: 'The database and uploaded documents.' },
  ],
  inputs: [
    { service: 'documenso', key: 'TZ', value: '$TZ', description: 'Your time zone.', required: false, main: false, secret: false },
    { service: 'documenso', key: 'PUBLIC_URL', value: 'http://192.168.68.17:6142', fill: 'auto', description: 'The address you open Documenso at.', required: false, main: true, secret: false },
    { service: 'documenso', key: 'DOCUMENSO_ADMIN_EMAIL', value: '', description: 'The account you sign up with becomes the admin. Leave blank for no admin.', required: false, main: true, secret: false },
    { service: 'documenso', key: 'SMTP_HOST', value: '', description: 'Email (SMTP) server.', required: false, main: false, secret: false },
    { service: 'documenso', key: 'SMTP_PASSWORD', value: '', description: 'SMTP password.', required: false, main: false, secret: true },
    { service: 'documenso', key: 'NEXT_PRIVATE_GOOGLE_CLIENT_ID', value: '', description: 'Google sign-in.', required: false, main: false, secret: false },
  ],
})

const creds = {
  fields: [
    { group: 'Web app', label: 'Address', value: 'http://192.168.68.17:6142', secret: false, url: true },
    { group: 'Mail viewer', label: 'Address', value: 'http://192.168.68.17:6142/mail/', secret: false, url: true },
    { group: 'Mail viewer', label: 'User', value: 'admin', secret: false, url: false },
    { group: 'Mail viewer', label: 'Password', value: 'kQ2-vb7Lr9xWm4Ta', secret: true, url: false },
  ],
  notes: ['Create your account on first visit. Sign-up emails land in the mail viewer.'],
}

// One install at a time: 4 s accepted, 10 s pulling images, then done (the box took 1 min 40 s).
let job: { started: number } | null = null
const jobNow = () => {
  const t = Date.now() - job!.started
  const done = t > 14000
  return {
    name: 'documenso', title: 'Documenso', icon: `${SITE}/apps/com.icestore.documenso/assets/icon.png`, kind: 'install', task_id: 't1',
    state: done ? 'succeeded' : 'running', phase: done ? 'completed' : t > 4000 ? 'pulling_images' : 'accepted',
    started: new Date(job!.started).toISOString(),
  }
}
const installJob = () => {
  job = { started: Date.now() }
  return jobNow()
}

const readBody = (req: NodeJS.ReadableStream) =>
  new Promise<unknown>((resolve) => {
    let raw = ''
    req.on('data', (c) => (raw += c))
    req.on('end', () => {
      try {
        resolve(raw ? JSON.parse(raw) : undefined)
      } catch {
        resolve(undefined)
      }
    })
  })

// Each user's choices, kept until the dev server stops.
let prefs: Record<string, unknown> = {}

// Files: /DATA and a USB stick beside it (internal/files/disks.go).
const GB = 1024 ** 3
const now = new Date().toISOString()
const entry = (path: string, name: string, dir: boolean, size = 0, kind = dir ? 'folder' : 'other') => ({
  name, path, dir, size, modified: now, mode: dir ? 'rwxr-xr-x' : 'rw-r--r--', kind,
})
const tree: Record<string, ReturnType<typeof entry>[]> = {
  '/': ['AppData', 'Backup', 'Documents', 'Downloads', 'Gallery', 'Media'].map((n) => entry('/' + n, n, true)),
  'USB_Stick:/': [
    entry('USB_Stick:/Music', 'Music', true),
    entry('USB_Stick:/Photos 2024', 'Photos 2024', true),
    entry('USB_Stick:/notes.txt', 'notes.txt', false, 2048, 'text'),
  ],
}

const dynamic: [RegExp, string, (m: RegExpMatchArray, body?: unknown) => unknown | Promise<unknown>][] = [
  [/^\/v2\/icedash\/prefs$/, 'GET', () => prefs],
  [/^\/v2\/icedash\/prefs$/, 'POST', (_m, body) => (prefs = { ...prefs, ...(body as object) })],
  [/^\/v2\/icedash\/files\/disks$/, 'GET', () => [
    { id: '', name: 'DATA', path: '/', main: true, trash: true, size: 222 * GB, free: 140 * GB },
    { id: 'USB_Stick', name: 'USB Stick', path: 'USB_Stick:/', main: false, trash: false, size: 58 * GB, free: 31 * GB },
  ]],
  [/^\/v2\/icedash\/modules$/, 'GET', () => ({ items: [{ name: 'icewhale_photos', title: 'Photos', url: '/modules/icewhale_photos/index.html' }] })],
  [/^\/v2\/icedash\/storage$/, 'GET', () => ({
    health: true,
    pools: [
      { name: 'ZimaOS-HD', kind: 'system', size: 238 * GB, used: 130 * GB, health: 'ok', files: '/', drives: [{ name: 'sda', health: true, temp: 34 }] },
      {
        name: 'Pool', kind: 'raid', level: 1, state: 'resyncing', progress: 42, size: 4000 * GB, used: 1200 * GB, health: 'busy',
        drives: [{ name: 'sdc', model: 'WD Red', health: true, temp: 38 }, { name: 'sdd', model: 'WD Red', health: true, temp: 39 }],
      },
      { name: 'USB Stick', kind: 'usb', size: 58 * GB, used: 27 * GB, health: 'ok', files: 'USB_Stick:/', drives: [{ name: 'sdb', health: true }] },
    ],
  })],
  [/^\/v2\/icedash\/catalog$/, 'GET', () => catalog()],
  [/^\/v2\/icedash\/catalog\/refresh$/, 'POST', () => catalog()],
  [/^\/v2\/icedash\/catalog\/([^/]+)\/setup$/, 'GET', (m) => setupView(m[1]!)],
  // Ports AppFlowy holds clash, as the dry run says on the box.
  [/^\/v2\/icedash\/places$/, 'GET', () => ({ items: [
    { name: 'Everett', region: 'Washington', country: 'United States', lat: 47.97898, lon: -122.20208, label: 'Everett, Washington, United States' },
    { name: 'Everett', region: 'Massachusetts', country: 'United States', lat: 42.40843, lon: -71.05366, label: 'Everett, Massachusetts, United States' },
  ] })],
  [/^\/v2\/icedash\/catalog\/([^/]+)\/check$/, 'POST', (m, body) => {
    // On the host network ZimaOS calls 6121 taken; the popup only warns.
    if (m[1]!.includes('watchyourlan')) return { ok: true, ports_in_use: [], suggest: {}, taken: ['6121'] }
    const ports = ((body as { ports?: Record<string, string> })?.ports ?? {}) as Record<string, string>
    const busy = Object.entries(ports).filter(([, p]) => p === '6101')
    return busy.length
      ? { ok: false, ports_in_use: ['6101'], suggest: Object.fromEntries(busy.map(([k]) => [k, '6102'])) }
      : { ok: true, ports_in_use: [], suggest: {} }
  }],
  [/^\/v2\/icedash\/catalog\/([^/]+)\/install$/, 'POST', () => installJob()],
  [/^\/v2\/icedash\/catalog\/([^/]+)$/, 'GET', async (m) => {
    const c = (await catalog()) as { apps: Record<string, string>[] }
    const app = c.apps.find((a) => a.id === m[1] || a.name === m[1])
    const meta = (await (await fetch(app!.meta_url!)).json()) as Record<string, unknown>
    meta.screenshot_link = ((meta.screenshot_link as string[]) ?? []).map((u) => (u.startsWith('/') ? SITE + u : u))
    return { app, meta }
  }],
  [/^\/v2\/icedash\/apps$/, 'GET', () => ({ items: appInfo })],
  [/^\/v2\/icedash\/jobs$/, 'GET', () => ({ items: job ? [jobNow()] : [] })],
  [/^\/v2\/icedash\/apps\/([^/]+)\/auto$/, 'POST', (m, body) => {
    const a = appInfo.find((x) => x.name === m[1])
    if (a) a.auto = !!(body as { on?: boolean })?.on
    return { name: m[1], auto: a?.auto }
  }],
  [/^\/v2\/icedash\/apps\/([^/]+)\/rollback$/, 'POST', (m) => {
    const a = appInfo.find((x) => x.name === m[1])
    if (a?.back) [a.version, a.latest, a.held, a.held_by, a.back, a.update] = [a.back, a.version, a.version, 'user', undefined, true]
    return { name: m[1], title: m[1], icon: '', kind: 'rollback', task_id: '', state: 'succeeded', phase: 'completed', started: new Date().toISOString() }
  }],
  [/^\/v2\/icedash\/apps\/([^/]+)\/credentials$/, 'GET', () => creds],
  [/^\/v2\/icedash\/apps\/([^/]+)\/frame$/, 'GET', (m) => frameCheck(m[1]!)],
  [/^\/v2\/icedash\/apps\/([^/]+)\/logs$/, 'GET', (m) => ({ name: m[1], text: 'Server starting\nServer running on port 3000\nScheduling 2 backup jobs\n' })],
  [/^\/v2\/icedash\/apps\/([^/]+)\/first-launch$/, 'GET', () => ({
    name: 'yuvomi', title: 'Yuvomi', tagline: 'Household receipts, shared shopping lists and spending insights.',
    steps: ['Sign in with the login above.', 'Change the password: Management, Users, then the key icon on your row.', 'Add a receipt from a photo, or start a shopping list.'],
    creds: { fields: [{ label: 'User', value: 'admin', secret: false, url: false }, { label: 'Password', value: 'admin', secret: true, url: false }], notes: [] },
  })],
]

/** The real app's headers decide, as the backend does (internal/apps/frame.go). */
async function frameCheck(name: string) {
  const a = appgrid.find((x) => x.name === name)
  if (!a?.port) return { name, frameable: false, reason: 'no address' }
  let url = `http://${BOX}:${a.port}/`
  for (let hop = 0; hop < 6; hop++) {
    let res: Response
    try {
      res = await fetch(url, { redirect: 'manual', signal: AbortSignal.timeout(4000) })
    } catch {
      return { name, frameable: true }
    }
    const xfo = res.headers.get('x-frame-options')
    if (xfo) return { name, frameable: false, reason: `X-Frame-Options: ${xfo}` }
    const fa = /frame-ancestors([^;]*)/i.exec(res.headers.get('content-security-policy') ?? '')
    if (fa && !/(^|\s)(\*|https?:)(\s|$)/.test(fa[1]!)) return { name, frameable: false, reason: 'frame-ancestors' }
    const loc = res.headers.get('location')
    if (res.status < 300 || res.status >= 400 || !loc) break
    const next = new URL(loc, url)
    if ((next.port || '80') !== a.port) break
    url = `http://${BOX}:${a.port}${next.pathname}${next.search}`
  }
  return { name, frameable: true }
}

export function mock(): Plugin {
  return {
    name: 'icedash-mock',
    apply: 'serve',
    transformIndexHtml: () => [
      { tag: 'script', children: `localStorage.setItem('access_token', ${JSON.stringify(fakeToken)})`, injectTo: 'head-prepend' },
    ],
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const path = (req.url ?? '').split('?')[0] ?? ''
        if (path === '/v2/icedash/files/list') {
          const want = new URL(req.url ?? '', 'http://x').searchParams.get('path') || '/'
          res.setHeader('Content-Type', 'application/json')
          res.end(JSON.stringify({ path: want, protected: false, entries: tree[want] ?? [], hidden: 0 }))
          return
        }
        const fn = routes[`${req.method} ${path}`]
        if (fn) {
          res.setHeader('Content-Type', 'application/json')
          res.end(JSON.stringify(fn()))
          return
        }
        for (const [re, method, h] of dynamic) {
          const m = path.match(re)
          if (m && req.method === method) {
            readBody(req)
              .then((body) => h(m, body))
              .then(
              (v) => {
                res.setHeader('Content-Type', 'application/json')
                res.end(JSON.stringify(v))
              },
              (e) => {
                res.statusCode = 502
                res.end(JSON.stringify({ code: 'upstream', error: String(e) }))
              },
            )
            return
          }
        }
        next()
      })
    },
  }
}
