import Clutter from 'gi://Clutter';
import GObject from 'gi://GObject';
import Gio from 'gi://Gio';
import GLib from 'gi://GLib';
import Shell from 'gi://Shell';
import St from 'gi://St';
import {Extension} from 'resource:///org/gnome/shell/extensions/extension.js';
import * as Main from 'resource:///org/gnome/shell/ui/main.js';
import * as PanelMenu from 'resource:///org/gnome/shell/ui/panelMenu.js';
import * as PopupMenu from 'resource:///org/gnome/shell/ui/popupMenu.js';

const SAMPLE_SECONDS = 2;
const AMBER_FROM = 0.85;
const RED_FROM = 0.95;
const CREDIT_FILE = '/home/infer/.local/share/backgrounds/credit';
const BAR_HEIGHT = 16;
const DOCK_MARGIN = 12;
const DOCK_APPS = ['chromium.desktop', 'org.gnome.Nautilus.desktop', 'org.gnome.TextEditor.desktop', 'org.gnome.Ptyxis.desktop'];

const METERS = [
    {key: 'cpu', icon: 'computer-symbolic', title: 'CPU'},
    {key: 'mem', icon: 'drive-harddisk-solidstate-symbolic', title: 'Memory'},
    {key: 'disk', icon: 'drive-harddisk-symbolic', title: 'Disk'},
    {key: 'net', icon: 'network-transmit-receive-symbolic', title: 'Network'},
    {key: 'gpu', icon: 'video-display-symbolic', title: 'GPU'},
];

function readFile(path) {
    try {
        const [ok, bytes] = GLib.file_get_contents(path);
        return ok ? new TextDecoder().decode(bytes) : '';
    } catch {
        return '';
    }
}

function cpuTicks() {
    const fields = readFile('/proc/stat').split('\n')[0].trim().split(/\s+/).slice(1).map(Number);
    const idle = fields[3] + fields[4];
    return {idle, total: fields.reduce((a, b) => a + b, 0)};
}

function memory() {
    const info = {};
    for (const line of readFile('/proc/meminfo').split('\n')) {
        const [key, value] = line.split(':');
        if (value)
            info[key] = Number(value.trim().split(' ')[0]) * 1024;
    }
    return {total: info.MemTotal, available: info.MemAvailable, cached: info.Cached};
}

function netBytes() {
    let received = 0, sent = 0;
    for (const line of readFile('/proc/net/dev').split('\n').slice(2)) {
        const [name, rest] = line.split(':');
        if (!rest || name.trim() === 'lo')
            continue;
        const fields = rest.trim().split(/\s+/).map(Number);
        received += fields[0];
        sent += fields[8];
    }
    return {received, sent};
}

function diskUse() {
    try {
        const info = Gio.File.new_for_path('/').query_filesystem_info('filesystem::size,filesystem::used', null);
        return {size: info.get_attribute_uint64('filesystem::size'), used: info.get_attribute_uint64('filesystem::used')};
    } catch {
        return null;
    }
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
        if (!/^\d+$/.test(pid))
            continue;
        const stat = readFile(`/proc/${pid}/stat`);
        const close = stat.lastIndexOf(')');
        if (close < 0)
            continue;
        const name = stat.slice(stat.indexOf('(') + 1, close);
        const fields = stat.slice(close + 2).split(' ');
        ticks.set(pid, {name, ticks: Number(fields[11]) + Number(fields[12])});
    }
    return ticks;
}

function busiest(before, after, cpuDelta, cpus) {
    let top = null;
    for (const [pid, now] of after) {
        const was = before.get(pid);
        if (!was)
            continue;
        const share = (now.ticks - was.ticks) / cpuDelta * cpus;
        if (!top || share > top.share)
            top = {name: now.name, share};
    }
    return top;
}

function fmtSize(bytes) {
    const units = ['B', 'KiB', 'MiB', 'GiB'];
    let i = 0;
    while (bytes >= 1024 && i < units.length - 1) {
        bytes /= 1024;
        i++;
    }
    return `${bytes < 10 && i > 0 ? bytes.toFixed(1) : Math.round(bytes)} ${units[i]}`;
}

function fmtRate(bytesPerSecond) {
    return `${fmtSize(bytesPerSecond)}/s`;
}

function pct(share) {
    return `${Math.round(share * 100)}%`;
}

function tone(share) {
    if (share >= RED_FROM)
        return 'red';
    if (share >= AMBER_FROM)
        return 'amber';
    return '';
}

class Meter {
    constructor(spec) {
        this.spec = spec;
        this.icon = new St.Icon({icon_name: spec.icon, style_class: 'computer-meter-icon'});
        this.bar = new St.Widget({style_class: 'computer-meter-bar', height: 2, y_align: Clutter.ActorAlign.END, y_expand: true});
        const well = new St.BoxLayout({style_class: 'computer-meter-well', vertical: true, height: BAR_HEIGHT});
        well.add_child(this.bar);
        this.box = new St.BoxLayout({style_class: 'computer-meter', y_align: Clutter.ActorAlign.CENTER});
        this.box.add_child(this.icon);
        this.box.add_child(well);
    }

    show(share) {
        const level = share == null ? 0 : Math.max(0, Math.min(1, share));
        this.bar.height = Math.max(2, Math.round(level * BAR_HEIGHT));
        this.box.set_style_class_name('computer-meter');
        if (share != null && tone(share))
            this.box.add_style_class_name(`computer-meter-${tone(share)}`);
    }
}

class Row extends PopupMenu.PopupBaseMenuItem {
    static {
        GObject.registerClass(this);
    }

    _init(spec) {
        super._init({reactive: false, style_class: 'computer-row'});
        const lines = new St.BoxLayout({vertical: true, x_expand: true});
        const title = new St.BoxLayout({style_class: 'computer-row-title'});
        title.add_child(new St.Icon({icon_name: spec.icon, style_class: 'computer-row-icon'}));
        title.add_child(new St.Label({text: spec.title, x_expand: true, style_class: 'computer-row-name'}));
        this.value = new St.Label({text: '', style_class: 'computer-row-value'});
        title.add_child(this.value);
        this.facts = new St.Label({text: '', style_class: 'computer-row-facts'});
        lines.add_child(title);
        lines.add_child(this.facts);
        this.add_child(lines);
    }

    show(value, facts) {
        this.value.text = value;
        this.facts.text = facts;
    }
}

class Sampler {
    constructor() {
        this.cpus = GLib.get_num_processors();
        this.cpu = cpuTicks();
        this.net = netBytes();
        this.procs = processTicks();
        this.at = GLib.get_monotonic_time();
        this.vulkan = {driver: '…', facts: 'Vulkan: probing…'};
        this.probeVulkan();
    }

    probeVulkan() {
        try {
            const launcher = Gio.SubprocessLauncher.new(Gio.SubprocessFlags.STDOUT_PIPE | Gio.SubprocessFlags.STDERR_PIPE);
            launcher.unsetenv('DISPLAY');
            launcher.unsetenv('WAYLAND_DISPLAY');
            const proc = launcher.spawnv(['vulkaninfo', '--summary']);
            proc.communicate_utf8_async(null, null, (p, res) => {
                try {
                    const [, out, err] = p.communicate_utf8_finish(res);
                    const device = out.match(/deviceName\s*=\s*(.+)/)?.[1]?.trim();
                    const driver = out.match(/driverName\s*=\s*(.+)/)?.[1]?.trim();
                    if (!device && err)
                        console.log(`computer: vulkaninfo: ${err.trim().split('\n').slice(0, 3).join(' / ')}`);
                    this.vulkan = device ? {driver, facts: `${device}  ${driver}`} : {driver: 'none', facts: 'no Vulkan device'};
                } catch (e) {
                    this.vulkan = {driver: 'none', facts: `Vulkan: ${e.message}`};
                }
                console.log(`computer: Vulkan: ${this.vulkan.facts}`);
            });
        } catch (e) {
            this.vulkan = {driver: 'none', facts: `Vulkan: ${e.message}`};
            console.log(`computer: Vulkan: ${this.vulkan.facts}`);
        }
    }

    sample() {
        const now = GLib.get_monotonic_time();
        const seconds = Math.max((now - this.at) / 1e6, 0.001);
        const cpu = cpuTicks(), net = netBytes(), procs = processTicks();
        const cpuDelta = Math.max(cpu.total - this.cpu.total, 1);
        const busy = 1 - (cpu.idle - this.cpu.idle) / cpuDelta;
        const mem = memory();
        const result = {
            busy,
            load: readFile('/proc/loadavg').split(' ')[0],
            cpus: this.cpus,
            top: busiest(this.procs, procs, cpuDelta, this.cpus),
            mem,
            memShare: mem.total ? 1 - mem.available / mem.total : 0,
            disk: diskUse(),
            received: (net.received - this.net.received) / seconds,
            sent: (net.sent - this.net.sent) / seconds,
            vulkan: this.vulkan,
        };
        this.cpu = cpu;
        this.net = net;
        this.procs = procs;
        this.at = now;
        return result;
    }
}

class Resources extends PanelMenu.Button {
    static {
        GObject.registerClass(this);
    }

    _init() {
        super._init(0.5, 'Resources', false);
        this.meters = Object.fromEntries(METERS.map(spec => [spec.key, new Meter(spec)]));
        const box = new St.BoxLayout({style_class: 'computer-meters'});
        for (const meter of Object.values(this.meters))
            box.add_child(meter.box);
        this.add_child(box);
        this.rows = Object.fromEntries(METERS.map(spec => {
            const row = new Row(spec);
            this.menu.addMenuItem(row);
            return [spec.key, row];
        }));
        this.menu.addMenuItem(new PopupMenu.PopupSeparatorMenuItem());
        this.credit = new PopupMenu.PopupMenuItem('', {reactive: false, style_class: 'computer-row-facts'});
        this.menu.addMenuItem(this.credit);
    }

    show(s) {
        const top = s.top && s.top.share >= 0.01 ? `  ${s.top.name} ${pct(s.top.share)}` : '';
        this.meters.cpu.show(s.busy);
        this.rows.cpu.show(pct(s.busy), `load ${s.load}  ${s.cpus} CPUs${top}`);
        this.meters.mem.show(s.memShare);
        this.rows.mem.show(pct(s.memShare), `${fmtSize(s.mem.total - s.mem.available)} of ${fmtSize(s.mem.total)}  cache ${fmtSize(s.mem.cached)}  free ${fmtSize(s.mem.available)}`);
        if (s.disk) {
            const share = s.disk.size ? s.disk.used / s.disk.size : 0;
            this.meters.disk.show(share);
            this.rows.disk.show(pct(share), `${fmtSize(s.disk.used)} of ${fmtSize(s.disk.size)}`);
        }
        this.meters.net.show(null);
        this.rows.net.show(`in ${fmtRate(s.received)}  out ${fmtRate(s.sent)}`, 'eth0 up');
        this.meters.gpu.show(null);
        this.rows.gpu.show(s.vulkan.driver, s.vulkan.facts);
        const credit = readFile(CREDIT_FILE).trim();
        this.credit.label.text = credit ? `Wallpaper by ${credit}` : 'The default wallpaper';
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

    destroy() {
        Main.layoutManager.disconnect(this.placed);
        this.label.destroy();
    }
}

export default class Computer extends Extension {
    enable() {
        global.context.unsafe_mode = true;
        this.sampler = new Sampler();
        this.resources = new Resources();
        Main.panel.addToStatusArea(this.uuid, this.resources, 0, 'right');
        this.dock = new Dock();
        this.credit = new Credit();
        this.timer = GLib.timeout_add_seconds(GLib.PRIORITY_DEFAULT, SAMPLE_SECONDS, () => {
            this.resources.show(this.sampler.sample());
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
        this.dock?.destroy();
        this.resources?.destroy();
        this.credit = this.dock = this.resources = this.sampler = null;
        global.context.unsafe_mode = false;
    }
}
