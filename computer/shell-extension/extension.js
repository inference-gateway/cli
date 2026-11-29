import Cairo from 'cairo';
import Clutter from 'gi://Clutter';
import GObject from 'gi://GObject';
import Graphene from 'gi://Graphene';
import Gio from 'gi://Gio';
import GLib from 'gi://GLib';
import Shell from 'gi://Shell';
import St from 'gi://St';
import {Extension} from 'resource:///org/gnome/shell/extensions/extension.js';
import * as Config from 'resource:///org/gnome/shell/misc/config.js';
import * as Util from 'resource:///org/gnome/shell/misc/util.js';
import * as BoxPointer from 'resource:///org/gnome/shell/ui/boxpointer.js';
import * as Main from 'resource:///org/gnome/shell/ui/main.js';
import * as MessageTray from 'resource:///org/gnome/shell/ui/messageTray.js';
import * as ModalDialog from 'resource:///org/gnome/shell/ui/modalDialog.js';
import * as PanelMenu from 'resource:///org/gnome/shell/ui/panelMenu.js';

const SAMPLE_SECONDS = 5;
const HISTORY_SAMPLES = 36;
const USER_HZ = 100;
const PID1_START_FIELD = 19;
const AMBER_FROM = 0.85;
const RED_FROM = 0.95;
const NET_EMPTY_RATE = 100;
const NET_FULL_RATE = 10 * 1024 * 1024;
const RATE_SCALE_FLOOR = 1024;
const FULL_FPS = 60;
const ICON_SIZE = 14;
const BAR_HEIGHT = 12;
const BAR_WIDTH = 4;
const NET_BAR_WIDTH = 2;
const BAR_GAP = 1;
const AREA_ALPHA = 0.14;
const TRACK_ALPHA = 0.22;
const CGROUP = '/sys/fs/cgroup';
const PRIMARY_LINK = 'eth0';
const NO_BREAK = '\u00a0';
const CREDIT_FILE = '/home/infer/.local/share/backgrounds/credit';
const SHELL_LOG = '/tmp/gnome-shell.log';
const SHELL_LOG_LINES = 200;
const ROUND_ICON_SIZE = 16;
const CUES_PATH = '/com/inference_gateway/Computer';
const CUES_INTERFACE = `<node>
  <interface name="com.inference_gateway.Computer.Cues">
    <method name="Driving"/>
    <method name="Pointer">
      <arg type="s" direction="in" name="action"/>
      <arg type="i" direction="in" name="x"/>
      <arg type="i" direction="in" name="y"/>
    </method>
    <method name="Keys">
      <arg type="s" direction="in" name="text"/>
    </method>
    <method name="Clear"/>
  </interface>
</node>`;
const CLICKS = new Set(['click', 'double_click', 'triple_click']);
const FRAME_BREATH_OPACITY = 115;
const FRAME_BREATH_MS = 1500;
const CURSOR_SIZE = 18;
const CURSOR_GLIDE_MS = 350;
const RIPPLE_SIZE = 64;
const RIPPLE_FROM_SCALE = 0.2;
const RIPPLE_TO_SCALE = 1.8;
const RIPPLE_MS = 550;
const KEYCAST_GAP = 10;
const KEYCAST_RISE = 8;
const KEYCAST_SHOW_MS = 150;
const KEYCAST_IDLE_MS = 1600;
const KEYCAST_MAX_CHARS = 60;
const DRIVE_IDLE_SECONDS = 30;
const DOCK_MARGIN = 12;
const DOCK_APPS = ['chromium.desktop', 'org.gnome.Nautilus.desktop', 'org.gnome.TextEditor.desktop', 'org.gnome.Ptyxis.desktop'];

const FOREGROUND = '#ededed';
const MUTED = '#a1a1a1';
const BASELINE = '#333333';
const WARN = '#f5a524';
const ERR = '#ff6166';
const TONES = {cpu: '#52a8ff', mem: '#b28cff', disk: '#3fcfb4', net: '#ff8ac6', gpu: '#e6c84f', vk: '#f0905a'};

const ICONS = {
    cpu: '<rect x="5" y="5" width="14" height="14" rx="2"/><rect x="9.5" y="9.5" width="5" height="5" rx="1"/><path d="M9 2v3M15 2v3M9 19v3M15 19v3M2 9h3M2 15h3M19 9h3M19 15h3"/>',
    mem: '<rect x="2" y="7" width="20" height="9" rx="1.5"/><path d="M6 10.5v2M10 10.5v2M14 10.5v2M18 10.5v2M5 16v2.5M9 16v2.5M15 16v2.5M19 16v2.5"/>',
    disk: '<ellipse cx="12" cy="6" rx="8" ry="3"/><path d="M4 6v12c0 1.66 3.58 3 8 3s8-1.34 8-3V6M4 12c0 1.66 3.58 3 8 3s8-1.34 8-3"/>',
    net: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a14 14 0 0 1 0 18a14 14 0 0 1 0-18"/>',
    gpu: '<rect x="2" y="6" width="20" height="11" rx="1.5"/><circle cx="9" cy="11.5" r="3"/><path d="M15 9.5v4M18 9.5v4M5 17v3h8v-3"/>',
    pulse: '<path d="M2 12h4l3-8 6 16 3-8h4"/>',
    log: '<path d="M4 5h16M4 10h16M4 15h10M4 20h7"/>',
    info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v5M12 8h.01"/>',
    restart: '<path d="M20 12a8 8 0 1 1-2.34-5.66"/><path d="M20 4v4h-4"/>',
    screenshot: '<path d="M4 8V5a1 1 0 0 1 1-1h3M16 4h3a1 1 0 0 1 1 1v3M20 16v3a1 1 0 0 1-1 1h-3M8 20H5a1 1 0 0 1-1-1v-3"/>',
    shuffle: '<path d="M3 7h3c4 0 6 10 10 10h5M18 14l3 3-3 3M3 17h3c1.6 0 2.9-1.6 4-3.5M14 9.5c1.1-1.4 2.3-2.5 4-2.5h3M18 4l3 3-3 3"/>',
    toggles: '<rect x="3" y="4" width="18" height="7" rx="3.5"/><circle cx="7.5" cy="7.5" r="1.5"/><rect x="3" y="13" width="18" height="7" rx="3.5"/><circle cx="16.5" cy="16.5" r="1.5"/>',
};

const RESOURCES = [
    {key: 'cpu', icon: 'cpu', title: 'CPU', bars: 1},
    {key: 'mem', icon: 'mem', title: 'Memory', bars: 1},
    {key: 'disk', icon: 'disk', title: 'Disk', bars: 1},
    {key: 'net', icon: 'net', title: 'Network', bars: 2},
    {key: 'gpu', icon: 'gpu', title: 'GPU', bars: 1},
    {key: 'vk', icon: 'gpu', title: 'Vulkan', bars: 0},
];

const strokeIcons = new Map();

/** A stroke icon from ICONS in one colour, as unkernel draws them (St only recolours filled symbolic icons). */
function strokeIcon(name, color) {
    const key = `${name}${color}`;
    if (!strokeIcons.has(key)) {
        const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="${color}" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${ICONS[name]}</svg>`;
        strokeIcons.set(key, Gio.BytesIcon.new(new GLib.Bytes(new TextEncoder().encode(svg))));
    }
    return strokeIcons.get(key);
}

function rgba(hex, alpha = 1) {
    const n = parseInt(hex.slice(1), 16);
    return [(n >> 16 & 255) / 255, (n >> 8 & 255) / 255, (n & 255) / 255, alpha];
}

function roundedRect(cr, x, y, width, height, radius) {
    const r = Math.min(radius, width / 2, height / 2);
    cr.newSubPath();
    cr.arc(x + width - r, y + r, r, -Math.PI / 2, 0);
    cr.arc(x + width - r, y + height - r, r, 0, Math.PI / 2);
    cr.arc(x + r, y + height - r, r, Math.PI / 2, Math.PI);
    cr.arc(x + r, y + r, r, Math.PI, 1.5 * Math.PI);
    cr.closePath();
}

function readFile(path) {
    try {
        const [ok, bytes] = GLib.file_get_contents(path);
        return ok ? new TextDecoder().decode(bytes) : '';
    } catch {
        return '';
    }
}

function statField(path, name) {
    const match = readFile(path).match(new RegExp(`^${name} (\\d+)`, 'm'));
    return match ? Number(match[1]) : null;
}

/** The CPUs this computer may use: its cgroup quota, else every online CPU. */
function cpuCapacity() {
    const [quota, period] = readFile(`${CGROUP}/cpu.max`).trim().split(' ');
    return quota && quota !== 'max' ? Number(quota) / Number(period) : GLib.get_num_processors();
}

/** This computer's memory from its cgroup, so a pod reports its own use and limit, not the node's. */
function memory() {
    const host = statField('/proc/meminfo', 'MemTotal:\\s*') * 1024;
    const limit = Number(readFile(`${CGROUP}/memory.max`).trim()) || host;
    const total = Math.min(limit, host);
    const current = Number(readFile(`${CGROUP}/memory.current`).trim());
    const cache = statField(`${CGROUP}/memory.stat`, 'file') ?? 0;
    return {total, used: Math.max(0, current - cache), cache, free: Math.max(0, total - current)};
}

function ioBytes() {
    let read = 0, written = 0;
    for (const [, r, w] of readFile(`${CGROUP}/io.stat`).matchAll(/rbytes=(\d+) wbytes=(\d+)/g)) {
        read += Number(r);
        written += Number(w);
    }
    return {read, written};
}

/** Traffic summed over every interface but loopback, named after eth0 or else the first one that is up. */
function network() {
    const net = {received: 0, sent: 0, links: []};
    for (const line of readFile('/proc/net/dev').split('\n').slice(2)) {
        const [name, rest] = line.split(':');
        if (!rest || name.trim() === 'lo')
            continue;
        const fields = rest.trim().split(/\s+/).map(Number);
        net.links.push({name: name.trim(), state: readFile(`/sys/class/net/${name.trim()}/operstate`).trim()});
        net.received += fields[0];
        net.sent += fields[8];
    }
    const link = net.links.find(l => l.name === PRIMARY_LINK) ?? net.links.find(l => l.state === 'up') ?? net.links[0];
    return {...net, name: link?.name ?? '', state: link?.state ?? ''};
}

function diskUse() {
    try {
        const info = Gio.File.new_for_path('/').query_filesystem_info('filesystem::size,filesystem::used', null);
        return {size: info.get_attribute_uint64('filesystem::size'), used: info.get_attribute_uint64('filesystem::used')};
    } catch {
        return null;
    }
}

function statFields(pid) {
    const stat = readFile(`/proc/${pid}/stat`);
    const close = stat.lastIndexOf(')');
    return close < 0 ? null : {name: stat.slice(stat.indexOf('(') + 1, close), fields: stat.slice(close + 2).split(' ')};
}

/** Seconds since this computer booted: since its first process started, not since the node did. */
function uptimeSeconds() {
    const host = Number(readFile('/proc/uptime').split(' ')[0]);
    const first = statFields(1);
    return first ? host - Number(first.fields[PID1_START_FIELD]) / USER_HZ : host;
}

function processTicks() {
    const ticks = new Map();
    let dir;
    try {
        dir = Gio.File.new_for_path('/proc').enumerate_children('standard::name', 0, null);
    } catch {
        return ticks;
    }
    let entry;
    while ((entry = dir.next_file(null))) {
        const pid = entry.get_name();
        const stat = /^\d+$/.test(pid) && statFields(pid);
        if (stat)
            ticks.set(pid, {name: stat.name, ticks: Number(stat.fields[11]) + Number(stat.fields[12])});
    }
    return ticks;
}

function busiest(before, after, seconds, cpus) {
    let top = null;
    for (const [pid, now] of after) {
        const was = before.get(pid);
        const share = was ? (now.ticks - was.ticks) / USER_HZ / seconds / cpus : 0;
        if (!top || share > top.share)
            top = {name: now.name, share};
    }
    return top;
}

/** The GPU's render node and its kernel driver, or null when the computer has none. */
function renderNode() {
    try {
        const nodes = Gio.File.new_for_path('/dev/dri').enumerate_children('standard::name', 0, null);
        let entry;
        while ((entry = nodes.next_file(null))) {
            const name = entry.get_name();
            if (name.startsWith('renderD'))
                return {name, driver: GLib.path_get_basename(GLib.file_read_link(`/sys/class/drm/${name}/device/driver`))};
        }
    } catch {
        return null;
    }
    return null;
}

function niceCeil(n) {
    if (!(n > 0))
        return 1;
    const power = 10 ** Math.floor(Math.log10(n));
    const f = n / power;
    return (f <= 1 ? 1 : f <= 2 ? 2 : f <= 5 ? 5 : 10) * power;
}

function rateScale(...series) {
    return niceCeil(Math.max(RATE_SCALE_FLOOR, ...series.flat().filter(Number.isFinite)));
}

function netLevel(rate) {
    return Math.min(1, Math.max(0, Math.log10(Math.max(1, rate) / NET_EMPTY_RATE) / Math.log10(NET_FULL_RATE / NET_EMPTY_RATE)));
}

function fmtSize(bytes) {
    const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
    let i = 0;
    while (bytes >= 1024 && i < units.length - 1) {
        bytes /= 1024;
        i++;
    }
    return `${bytes < 100 && i > 0 ? bytes.toFixed(1) : Math.round(bytes)} ${units[i]}`;
}

function fmtRate(bytesPerSecond) {
    return `${fmtSize(bytesPerSecond)}/s`;
}

function fmtFps(fps) {
    return `${fps < 10 ? fps.toFixed(1) : Math.round(fps)} fps`;
}

function fmtUptime(seconds) {
    const s = Math.floor(seconds);
    const d = Math.floor(s / 86400), h = Math.floor(s / 3600) % 24, m = Math.floor(s / 60) % 60, sec = s % 60;
    const two = n => String(n).padStart(2, '0');
    if (d)
        return `${d} d ${h} h`;
    if (h)
        return `${h} h ${two(m)} m`;
    return m ? `${m} m ${two(sec)} s` : `${sec} s`;
}

function pct(share) {
    return Number.isFinite(share) ? `${Math.round(share * 100)}%` : '–';
}

function toneColor(share) {
    if (share >= RED_FROM)
        return ERR;
    return share >= AMBER_FROM ? WARN : FOREGROUND;
}

/** A panel meter's slim vertical bars on faint tracks, filled from the bottom (the network's two: in, out). */
class Bars {
    constructor(count) {
        this.values = Array(count).fill(null);
        this.color = FOREGROUND;
        const width = count > 1 ? count * NET_BAR_WIDTH + (count - 1) * BAR_GAP : BAR_WIDTH;
        this.actor = new St.DrawingArea({width, height: BAR_HEIGHT, y_align: Clutter.ActorAlign.CENTER});
        this.actor.connect('repaint', area => this.paint(area));
    }

    show(values, color) {
        this.values = values;
        this.color = color;
        this.actor.queue_repaint();
    }

    paint(area) {
        const cr = area.get_context();
        const width = this.values.length > 1 ? NET_BAR_WIDTH : BAR_WIDTH;
        this.values.forEach((value, i) => {
            const x = i * (width + BAR_GAP);
            const height = value > 0 ? Math.max(1.5, Math.min(1, value) * BAR_HEIGHT) : 0;
            cr.setSourceRGBA(1, 1, 1, TRACK_ALPHA);
            roundedRect(cr, x, 0, width, BAR_HEIGHT, 1);
            cr.fill();
            if (!height)
                return;
            cr.setSourceRGBA(...rgba(this.color));
            roundedRect(cr, x, BAR_HEIGHT - height, width, height, 1);
            cr.fill();
        });
        cr.$dispose();
    }
}

/** A history sparkline over the last HISTORY_SAMPLES samples, newest on the right, the first series with its area. */
class Spark {
    constructor() {
        this.series = [];
        this.max = 1;
        this.actor = new St.DrawingArea({style_class: 'computer-spark', x_expand: true, y_align: Clutter.ActorAlign.CENTER});
        this.actor.connect('repaint', area => this.paint(area));
    }

    show(series, max) {
        this.series = series;
        this.max = max || 1;
        this.actor.queue_repaint();
    }

    paint(area) {
        const cr = area.get_context();
        const [width, height] = area.get_surface_size();
        const step = width / (HISTORY_SAMPLES - 1);
        const y = value => height - 1 - Math.min(value, this.max) / this.max * (height - 2.5);
        cr.setLineWidth(1);
        cr.setSourceRGBA(...rgba(BASELINE));
        cr.moveTo(0, height - 0.5);
        cr.lineTo(width, height - 0.5);
        cr.stroke();
        cr.setLineWidth(1.5);
        cr.setLineJoin(Cairo.LineJoin.ROUND);
        cr.setLineCap(Cairo.LineCap.ROUND);
        this.series.forEach(({values, color}, index) => {
            const points = values.map((v, i) => [width - (values.length - 1 - i) * step, v]).filter(([, v]) => Number.isFinite(v));
            if (points.length === 1)
                points.unshift([points[0][0] - 2, points[0][1]]);
            if (!points.length)
                return;
            const trace = () => points.forEach(([x, v], i) => (i ? cr.lineTo(x, y(v)) : cr.moveTo(x, y(v))));
            if (index === 0) {
                trace();
                cr.lineTo(points.at(-1)[0], height);
                cr.lineTo(points[0][0], height);
                cr.closePath();
                cr.setSourceRGBA(...rgba(color, AREA_ALPHA));
                cr.fill();
            }
            trace();
            cr.setSourceRGBA(...rgba(color));
            cr.stroke();
        });
        cr.$dispose();
    }
}

/** A panel meter: the resource's icon and its bars, amber from 85% and red from 95% when toned. */
class Meter {
    constructor(spec) {
        this.spec = spec;
        this.color = FOREGROUND;
        this.icon = new St.Icon({gicon: strokeIcon(spec.icon, FOREGROUND), icon_size: ICON_SIZE, style_class: 'computer-meter-icon'});
        this.bars = new Bars(spec.bars);
        this.box = new St.BoxLayout({style_class: 'computer-meter', reactive: true, track_hover: true, y_align: Clutter.ActorAlign.CENTER});
        this.box.add_child(this.icon);
        this.box.add_child(this.bars.actor);
    }

    mark(current) {
        if (current)
            this.box.add_style_class_name('computer-meter-current');
        else
            this.box.remove_style_class_name('computer-meter-current');
    }

    show(values, toned) {
        const color = toned ? toneColor(Math.max(...values.map(v => v ?? 0))) : FOREGROUND;
        if (color !== this.color)
            this.icon.gicon = strokeIcon(this.spec.icon, color);
        this.color = color;
        this.bars.show(values, color);
    }
}

/** A resource in the glance: icon in its tone, name, sparkline and value on one line, its facts under them. */
class Row {
    constructor(spec) {
        this.spec = spec;
        this.spark = new Spark();
        this.value = new St.Label({style_class: 'computer-row-value', y_align: Clutter.ActorAlign.CENTER});
        this.facts = new St.Label({style_class: 'computer-row-facts'});
        this.facts.clutter_text.line_wrap = true;
        const line = new St.BoxLayout({style_class: 'computer-row-line'});
        line.add_child(new St.Icon({gicon: strokeIcon(spec.icon, TONES[spec.key]), icon_size: ICON_SIZE, y_align: Clutter.ActorAlign.CENTER}));
        line.add_child(new St.Label({text: spec.title, style_class: 'computer-row-name', y_align: Clutter.ActorAlign.CENTER}));
        line.add_child(this.spark.actor);
        line.add_child(this.value);
        this.actor = new St.BoxLayout({vertical: true, style_class: 'computer-row'});
        this.actor.add_child(line);
        this.actor.add_child(this.facts);
    }

    show(value, facts, series = [], max = 1) {
        this.value.text = value;
        this.facts.text = facts.filter(Boolean).map(fact => fact.replaceAll(' ', NO_BREAK)).join('  ');
        this.spark.show(series.map(s => ({color: TONES[this.spec.key], ...s})), max);
    }

    mark(current) {
        if (current)
            this.actor.add_style_class_name('computer-row-current');
        else
            this.actor.remove_style_class_name('computer-row-current');
    }
}

/** Reads this computer's resources every SAMPLE_SECONDS: its cgroup, its network namespace and its compositor's frames. */
class Sampler {
    constructor() {
        this.cpus = cpuCapacity();
        this.cpu = statField(`${CGROUP}/cpu.stat`, 'usage_usec');
        this.net = network();
        this.io = ioBytes();
        this.procs = processTicks();
        this.at = GLib.get_monotonic_time();
        this.frames = 0;
        this.painted = global.stage.connect('after-paint', () => this.frames++);
        this.gpu = renderNode();
        this.vulkan = {state: 'probing', facts: []};
        this.probeVulkan();
    }

    probeVulkan() {
        const settle = (out, error) => {
            const field = name => out.match(new RegExp(`${name}\\s*=\\s*(.+)`))?.[1]?.trim();
            this.vulkan = field('deviceName')
                ? {state: field('driverName'), facts: [field('deviceName'), `Vulkan ${field('apiVersion')}`, field('driverInfo')]}
                : {state: 'none', facts: [error || 'no Vulkan device']};
            console.log(`computer: Vulkan: ${this.vulkan.state} ${this.vulkan.facts.join(', ')}`);
        };
        try {
            const launcher = Gio.SubprocessLauncher.new(Gio.SubprocessFlags.STDOUT_PIPE | Gio.SubprocessFlags.STDERR_PIPE);
            launcher.unsetenv('DISPLAY');
            launcher.unsetenv('WAYLAND_DISPLAY');
            launcher.spawnv(['vulkaninfo', '--summary']).communicate_utf8_async(null, null, (proc, res) => {
                try {
                    const [, out, err] = proc.communicate_utf8_finish(res);
                    settle(out, (err ?? '').trim().split('\n')[0]);
                } catch (e) {
                    settle('', e.message);
                }
            });
        } catch (e) {
            settle('', e.message);
        }
    }

    sample() {
        const now = GLib.get_monotonic_time();
        const seconds = Math.max((now - this.at) / 1e6, 0.001);
        const cpu = statField(`${CGROUP}/cpu.stat`, 'usage_usec'), net = network(), io = ioBytes(), procs = processTicks();
        const result = {
            cpu: cpu != null && this.cpu != null ? (cpu - this.cpu) / 1e6 / seconds / this.cpus : null,
            cpus: this.cpus,
            top: busiest(this.procs, procs, seconds, this.cpus),
            mem: memory(),
            disk: diskUse(),
            read: (io.read - this.io.read) / seconds,
            written: (io.written - this.io.written) / seconds,
            net,
            rx: (net.received - this.net.received) / seconds,
            tx: (net.sent - this.net.sent) / seconds,
            fps: this.frames / seconds,
            gpu: this.gpu,
            vulkan: this.vulkan,
            uptime: uptimeSeconds(),
        };
        Object.assign(this, {cpu, net, io, procs, at: now, frames: 0});
        return result;
    }

    destroy() {
        global.stage.disconnect(this.painted);
    }
}

/** The top bar's resource meters and their glance: one row per resource with three minutes of history. */
class Resources extends PanelMenu.Button {
    static {
        GObject.registerClass(this);
    }

    _init() {
        super._init(0.5, 'Resources', false);
        this.add_style_class_name('computer-resources');
        this.history = [];
        this.current = null;
        this.meters = {};
        const box = new St.BoxLayout({style_class: 'computer-meters'});
        for (const spec of RESOURCES.filter(r => r.bars)) {
            const meter = new Meter(spec);
            meter.box.connect('button-press-event', () => {
                this.current = spec.key;
                return Clutter.EVENT_PROPAGATE;
            });
            this.meters[spec.key] = meter;
            box.add_child(meter.box);
        }
        this.add_child(box);
        this.rows = Object.fromEntries(RESOURCES.map(spec => [spec.key, new Row(spec)]));
        this.menu.actor.add_style_class_name('computer-glance-menu');
        this.menu.box.add_child(this.glance());
        this.menu.connect('open-state-changed', (_menu, open) => {
            for (const [key, row] of Object.entries(this.rows))
                row.mark(open && (key === this.current || (this.current === 'gpu' && key === 'vk')));
            for (const [key, meter] of Object.entries(this.meters))
                meter.mark(open && key === this.current);
            if (!open)
                this.current = null;
        });
    }

    glance() {
        const glance = new St.BoxLayout({vertical: true, style_class: 'computer-glance'});
        for (const row of Object.values(this.rows))
            glance.add_child(row.actor);
        return glance;
    }

    show(s) {
        this.history = [...this.history, s].slice(-HISTORY_SAMPLES);
        const over = get => this.history.map(get);
        const diskShare = s.disk?.size ? s.disk.used / s.disk.size : null;
        const top = s.top?.share >= 0.005 && `${s.top.name} ${pct(s.top.share)}`;

        this.meters.cpu.show([s.cpu], true);
        this.meters.mem.show([s.mem.used / s.mem.total], true);
        this.meters.disk.show([diskShare], true);
        this.meters.net.show([netLevel(s.rx), netLevel(s.tx)], false);
        this.meters.gpu.show([s.fps / FULL_FPS], false);

        this.rows.cpu.show(pct(s.cpu), [`${s.cpus} CPU${s.cpus === 1 ? '' : 's'}`, top], [{values: over(h => h.cpu)}], 1);
        this.rows.mem.show(pct(s.mem.used / s.mem.total),
            [`${fmtSize(s.mem.used)} of ${fmtSize(s.mem.total)}`, `cache ${fmtSize(s.mem.cache)}`, `free ${fmtSize(s.mem.free)}`],
            [{values: over(h => h.mem.used)}], s.mem.total);
        const read = over(h => h.read), written = over(h => h.written);
        this.rows.disk.show(pct(diskShare),
            [s.disk && `${fmtSize(s.disk.used)} of ${fmtSize(s.disk.size)}`, `read ${fmtRate(s.read)}`, `write ${fmtRate(s.written)}`],
            [{values: read}, {values: written, color: MUTED}], rateScale(read, written));
        const rx = over(h => h.rx), tx = over(h => h.tx);
        this.rows.net.show(`↓ ${fmtRate(s.rx)}  ↑ ${fmtRate(s.tx)}`,
            [`${s.net.name} ${s.net.state}`.trim(), `in ${fmtSize(s.net.received)}`, `out ${fmtSize(s.net.sent)}`],
            [{values: rx}, {values: tx, color: MUTED}], rateScale(rx, tx));
        const fps = over(h => h.fps);
        this.rows.gpu.show(fmtFps(s.fps),
            ['desktop frames', s.gpu ? `${s.gpu.name} ${s.gpu.driver}` : 'no GPU, software rendering'],
            [{values: fps}], niceCeil(Math.max(...fps)));
        this.rows.vk.show(s.vulkan.state, s.vulkan.facts);
    }
}

class Dock {
    constructor() {
        this.box = new St.BoxLayout({style_class: 'computer-dock', reactive: true});
        const apps = Shell.AppSystem.get_default();
        this.box.add_child(this.tile(new St.Icon({icon_name: 'view-app-grid-symbolic', icon_size: 24}), () => Main.overview.showApps()));
        for (const id of DOCK_APPS) {
            const app = apps.lookup_app(id);
            if (app)
                this.box.add_child(this.tile(app.create_icon_texture(28), () => app.activate()));
        }
        Main.layoutManager.addChrome(this.box, {affectsInputRegion: true, trackFullscreen: true});
        this.place();
        this.placed = Main.layoutManager.connect('monitors-changed', () => this.place());
    }

    tile(icon, onClick) {
        const button = new St.Button({style_class: 'computer-dock-tile', child: icon, can_focus: true});
        button.connect('clicked', onClick);
        return button;
    }

    place() {
        const monitor = Main.layoutManager.primaryMonitor;
        if (!monitor)
            return;
        const [, width] = this.box.get_preferred_width(-1);
        const [, height] = this.box.get_preferred_height(-1);
        this.box.set_position(monitor.x + Math.round((monitor.width - width) / 2), monitor.y + monitor.height - height - DOCK_MARGIN);
    }

    destroy() {
        Main.layoutManager.disconnect(this.placed);
        this.box.destroy();
    }
}

class Credit {
    constructor() {
        this.label = new St.Label({style_class: 'computer-credit', text: readFile(CREDIT_FILE).trim()});
        Main.layoutManager.addChrome(this.label, {affectsInputRegion: false});
        this.place();
        this.placed = Main.layoutManager.connect('monitors-changed', () => this.place());
    }

    place() {
        const monitor = Main.layoutManager.primaryMonitor;
        if (!monitor)
            return;
        const [, width] = this.label.get_preferred_width(-1);
        const [, height] = this.label.get_preferred_height(-1);
        this.label.set_position(monitor.x + monitor.width - width - DOCK_MARGIN, monitor.y + monitor.height - height - DOCK_MARGIN);
    }

    refresh() {
        this.label.text = readFile(CREDIT_FILE).trim();
        this.place();
    }

    destroy() {
        Main.layoutManager.disconnect(this.placed);
        this.label.destroy();
    }
}

/**
 * Turns on unsafe mode, which lets the daemon take screenshots and place windows, and withdraws the banner
 * GNOME posts for it, whose Undo would take that away from the daemon.
 */
function enterUnsafeMode() {
    const source = MessageTray.getSystemSource();
    const before = new Set(source.notifications);
    global.context.unsafe_mode = true;
    source.notifications.filter(n => !before.has(n)).forEach(n => n.destroy());
}

/** Keeps an actor hidden although GNOME shows it again on its own; returns what reveals it again. */
function keepHidden(actor, reveal = () => actor.show()) {
    actor.hide();
    const shown = actor.connect('notify::visible', () => actor.visible && actor.hide());
    return () => {
        actor.disconnect(shown);
        reveal();
    };
}

function rule() {
    return new St.Widget({style_class: 'computer-glance-rule'});
}

/** About this computer, as unkernel's About lists its build: faint names, muted values. */
class About extends ModalDialog.ModalDialog {
    static {
        GObject.registerClass(this);
    }

    _init() {
        super._init({styleClass: 'computer-about'});
        this.names = new St.BoxLayout({vertical: true, style_class: 'computer-about-names'});
        this.values = new St.BoxLayout({vertical: true, style_class: 'computer-about-values'});
        const facts = new St.BoxLayout({style_class: 'computer-about-facts'});
        facts.add_child(this.names);
        facts.add_child(this.values);
        this.contentLayout.add_child(new St.Label({text: 'About this computer', style_class: 'computer-about-title'}));
        this.contentLayout.add_child(facts);
        this.addButton({label: 'Close', action: () => this.close(), key: Clutter.KEY_Escape});
        const os = readFile('/etc/os-release').match(/^PRETTY_NAME="?([^"\n]+)/m)?.[1];
        this.fact('System', os);
        this.fact('Desktop', `GNOME Shell ${Config.PACKAGE_VERSION}`);
        this.fact('Kernel', readFile('/proc/sys/kernel/osrelease').trim());
        const infer = this.fact('infer', '…');
        this.fact('CPUs', String(cpuCapacity()));
        this.fact('Memory', fmtSize(memory().total));
        Gio.Subprocess.new(['infer', 'version'], Gio.SubprocessFlags.STDOUT_PIPE).communicate_utf8_async(null, null, (proc, res) => {
            try {
                infer.text = proc.communicate_utf8_finish(res)[1].trim().replace(/^infer /, '');
            } catch (e) {
                infer.text = e.message;
            }
        });
    }

    fact(name, value) {
        const label = new St.Label({text: value ?? '–'});
        this.names.add_child(new St.Label({text: name}));
        this.values.add_child(label);
        return label;
    }
}

/**
 * unkernel's Control Center in place of GNOME's quick settings: the computer's state and uptime,
 * a screenshot and a new wallpaper, then what to open, and Restart, which stops the daemon (PID 1)
 * so the container restarts.
 */
class ControlCenter extends PanelMenu.Button {
    static {
        GObject.registerClass(this);
    }

    _init({openResources, onWallpaper}) {
        super._init(0.5, 'Control Center', false);
        this.add_style_class_name('computer-cc-button');
        this.add_child(new St.Icon({gicon: strokeIcon('toggles', FOREGROUND), icon_size: ICON_SIZE, style_class: 'computer-meter-icon'}));
        this.onWallpaper = onWallpaper;
        this.uptime = new St.Label({style_class: 'computer-cc-uptime', x_expand: true, y_align: Clutter.ActorAlign.CENTER});
        const box = new St.BoxLayout({vertical: true, style_class: 'computer-cc'});
        box.add_child(this.header());
        box.add_child(rule());
        box.add_child(this.item('pulse', 'System…', openResources));
        box.add_child(this.item('log', 'Desktop log', () => Util.spawn(['ptyxis', '--new-window', '--', 'tail', '-n', String(SHELL_LOG_LINES), '-f', SHELL_LOG])));
        box.add_child(this.item('info', 'About this computer', () => new About().open()));
        box.add_child(rule());
        box.add_child(this.item('restart', 'Restart', () => Util.spawn(['kill', '-TERM', '1'])));
        this.menu.actor.add_style_class_name('computer-glance-menu');
        this.menu.box.add_child(box);
    }

    header() {
        const header = new St.BoxLayout({style_class: 'computer-cc-header'});
        header.add_child(new St.Widget({style_class: 'computer-cc-dot', y_align: Clutter.ActorAlign.CENTER}));
        header.add_child(new St.Label({text: 'Running', style_class: 'computer-cc-state', y_align: Clutter.ActorAlign.CENTER}));
        header.add_child(this.uptime);
        header.add_child(this.round('screenshot', 'Take a screenshot', () => Main.screenshotUI.open()));
        header.add_child(this.round('shuffle', 'New wallpaper', () => this.newWallpaper()));
        return header;
    }

    round(icon, name, act) {
        const button = new St.Button({style_class: 'computer-cc-round', accessible_name: name, can_focus: true, y_align: Clutter.ActorAlign.CENTER,
            child: new St.Icon({gicon: strokeIcon(icon, FOREGROUND), icon_size: ROUND_ICON_SIZE})});
        button.connect('clicked', () => this.act(act));
        return button;
    }

    item(icon, label, act) {
        const line = new St.BoxLayout({style_class: 'computer-cc-line', x_expand: true});
        line.add_child(new St.Icon({gicon: strokeIcon(icon, MUTED), icon_size: ROUND_ICON_SIZE, y_align: Clutter.ActorAlign.CENTER}));
        line.add_child(new St.Label({text: label, style_class: 'computer-cc-label', y_align: Clutter.ActorAlign.CENTER}));
        const button = new St.Button({style_class: 'computer-cc-item', can_focus: true, x_expand: true, child: line});
        button.connect('clicked', () => this.act(act));
        return button;
    }

    act(action) {
        this.menu.close(BoxPointer.PopupAnimation.NONE);
        action();
    }

    newWallpaper() {
        const monitor = Main.layoutManager.primaryMonitor;
        Gio.Subprocess.new(['computer-wallpaper', `${monitor.width}x${monitor.height}`], Gio.SubprocessFlags.NONE)
            .wait_async(null, () => this.onWallpaper());
    }

    show(uptime) {
        this.uptime.text = `up ${fmtUptime(uptime)}`;
    }
}

/** Animates on the frame clock, as GNOME turns its own easing off when it renders in software. */
function animate(actor, {duration, mode, repeat = false, onFrame, onDone}) {
    const timeline = new Clutter.Timeline({actor, duration, progress_mode: mode, repeat_count: repeat ? -1 : 0, auto_reverse: repeat});
    timeline.connect('new-frame', () => onFrame(timeline.get_progress()));
    if (onDone)
        timeline.connect('completed', onDone);
    timeline.start();
    return timeline;
}

function lerp(from, to, progress) {
    return from + (to - from) * progress;
}

function shortKeys(text) {
    const line = text.replaceAll('\n', '⏎');
    return line.length > KEYCAST_MAX_CHARS ? `…${line.slice(-KEYCAST_MAX_CHARS)}` : line;
}

/**
 * What the agent does with the computer, drawn on it for a person watching, as the desktop app's
 * overlay draws it: a breathing border while the agent drives, a cursor gliding from the pointer to
 * each target, a ripple on a click, the keys it types above the dock. The daemon sends the cues over
 * D-Bus, Clear when a person takes the screen over, and the border fades once the agent rests.
 */
class Cues {
    constructor(dock) {
        this.dock = dock;
        this.frame = new St.Widget({style_class: 'computer-cue-frame', visible: false});
        this.cursor = new St.Widget({style_class: 'computer-cue-cursor', width: CURSOR_SIZE, height: CURSOR_SIZE, visible: false});
        this.keycast = new St.Label({style_class: 'computer-cue-keycast', visible: false});
        for (const actor of [this.frame, this.cursor, this.keycast])
            Main.layoutManager.addTopChrome(actor, {affectsInputRegion: false});
        this.service = Gio.DBusExportedObject.wrapJSObject(CUES_INTERFACE, this);
        this.service.export(Gio.DBus.session, CUES_PATH);
    }

    Driving() {
        this.drive();
    }

    Pointer(action, x, y) {
        this.drive();
        this.glide(x, y);
        if (CLICKS.has(action))
            this.ripple(x, y);
    }

    Keys(text) {
        this.drive();
        this.cast(shortKeys(text));
    }

    Clear() {
        this.rest();
        this.hideKeycast();
    }

    drive() {
        const monitor = Main.layoutManager.primaryMonitor;
        if (!this.frame.visible && monitor) {
            this.frame.set_position(monitor.x, monitor.y);
            this.frame.set_size(monitor.width, monitor.height);
            this.frame.opacity = 255;
            this.frame.show();
            this.breath = animate(this.frame, {duration: FRAME_BREATH_MS, mode: Clutter.AnimationMode.EASE_IN_OUT_SINE, repeat: true,
                onFrame: p => (this.frame.opacity = lerp(255, FRAME_BREATH_OPACITY, p))});
        }
        this.restAfter(DRIVE_IDLE_SECONDS);
    }

    glide(x, y) {
        const half = CURSOR_SIZE / 2;
        if (!this.cursor.visible) {
            const [px, py] = global.get_pointer();
            this.cursor.set_position(px - half, py - half);
            this.cursor.show();
        }
        this.glideLine?.stop();
        const [fromX, fromY] = this.cursor.get_position();
        this.glideLine = animate(this.cursor, {duration: CURSOR_GLIDE_MS, mode: Clutter.AnimationMode.EASE_OUT_QUART,
            onFrame: p => this.cursor.set_position(lerp(fromX, x - half, p), lerp(fromY, y - half, p))});
    }

    ripple(x, y) {
        const ring = new St.Widget({style_class: 'computer-cue-ripple', width: RIPPLE_SIZE, height: RIPPLE_SIZE,
            x: x - RIPPLE_SIZE / 2, y: y - RIPPLE_SIZE / 2, pivot_point: new Graphene.Point({x: 0.5, y: 0.5}),
            scale_x: RIPPLE_FROM_SCALE, scale_y: RIPPLE_FROM_SCALE});
        Main.layoutManager.addTopChrome(ring, {affectsInputRegion: false});
        animate(ring, {duration: RIPPLE_MS, mode: Clutter.AnimationMode.EASE_OUT_QUAD,
            onFrame: p => {
                ring.set_scale(lerp(RIPPLE_FROM_SCALE, RIPPLE_TO_SCALE, p), lerp(RIPPLE_FROM_SCALE, RIPPLE_TO_SCALE, p));
                ring.opacity = lerp(255, 0, p);
            },
            onDone: () => ring.destroy()});
    }

    cast(text) {
        this.keycast.text = text;
        const monitor = Main.layoutManager.primaryMonitor;
        const [, width] = this.keycast.get_preferred_width(-1);
        const [, height] = this.keycast.get_preferred_height(width);
        this.keycast.set_position(monitor.x + Math.round((monitor.width - width) / 2), this.dock.box.y - height - KEYCAST_GAP);
        this.castLine?.stop();
        this.keycast.opacity = 0;
        this.keycast.translation_y = KEYCAST_RISE;
        this.keycast.show();
        this.castLine = animate(this.keycast, {duration: KEYCAST_SHOW_MS, mode: Clutter.AnimationMode.EASE_OUT_QUAD,
            onFrame: p => {
                this.keycast.opacity = lerp(0, 255, p);
                this.keycast.translation_y = lerp(KEYCAST_RISE, 0, p);
            }});
        this.clearTimer('keycastTimer');
        this.keycastTimer = GLib.timeout_add(GLib.PRIORITY_DEFAULT, KEYCAST_IDLE_MS, () => {
            this.keycastTimer = null;
            this.hideKeycast();
            return GLib.SOURCE_REMOVE;
        });
    }

    hideKeycast() {
        this.clearTimer('keycastTimer');
        this.castLine?.stop();
        this.keycast.hide();
    }

    restAfter(seconds) {
        this.clearTimer('restTimer');
        this.restTimer = GLib.timeout_add_seconds(GLib.PRIORITY_DEFAULT, seconds, () => {
            this.restTimer = null;
            this.rest();
            return GLib.SOURCE_REMOVE;
        });
    }

    rest() {
        this.clearTimer('restTimer');
        this.breath?.stop();
        this.glideLine?.stop();
        this.frame.hide();
        this.cursor.hide();
    }

    clearTimer(name) {
        if (this[name])
            GLib.source_remove(this[name]);
        this[name] = null;
    }

    destroy() {
        this.service.unexport();
        this.rest();
        this.hideKeycast();
        for (const actor of [this.frame, this.cursor, this.keycast])
            actor.destroy();
    }
}

export default class Computer extends Extension {
    enable() {
        enterUnsafeMode();
        this.showSharing = keepHidden(Main.panel.statusArea.screenSharing, () => {});
        this.showQuickSettings = keepHidden(Main.panel.statusArea.quickSettings.container);
        this.showDash = keepHidden(Main.overview.dash);
        this.sampler = new Sampler();
        this.resources = new Resources();
        Main.panel.addToStatusArea(this.uuid, this.resources, 0, 'right');
        this.dock = new Dock();
        this.cues = new Cues(this.dock);
        this.credit = new Credit();
        this.controlCenter = new ControlCenter({
            openResources: () => this.resources.menu.open(),
            onWallpaper: () => this.credit.refresh(),
        });
        Main.panel.addToStatusArea(`${this.uuid}-control-center`, this.controlCenter, Main.panel._rightBox.get_n_children(), 'right');
        this.timer = GLib.timeout_add_seconds(GLib.PRIORITY_DEFAULT, SAMPLE_SECONDS, () => {
            const sample = this.sampler.sample();
            this.resources.show(sample);
            this.controlCenter.show(sample.uptime);
            return GLib.SOURCE_CONTINUE;
        });
        this.started = Main.layoutManager.connect('startup-complete', () => Main.overview.hide());
        if (!Main.layoutManager._startingUp)
            Main.overview.hide();
    }

    disable() {
        if (this.timer)
            GLib.source_remove(this.timer);
        this.timer = null;
        Main.layoutManager.disconnect(this.started);
        this.credit?.destroy();
        this.cues?.destroy();
        this.dock?.destroy();
        this.resources?.destroy();
        this.sampler?.destroy();
        this.credit = this.cues = this.dock = this.resources = this.sampler = null;
        this.controlCenter?.destroy();
        this.showDash?.();
        this.showQuickSettings?.();
        this.showSharing?.();
        this.controlCenter = this.showDash = this.showQuickSettings = this.showSharing = null;
        global.context.unsafe_mode = false;
    }
}
