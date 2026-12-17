// A viewer acknowledges a frame only after it has decoded and painted it.
// A replacement view, paused view or lost connection cannot inherit that acknowledgement.
(function () {
  'use strict';

  const frameInterval = 334;
  const mouseButtons = ['left', 'middle', 'right'];
  const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
  const setText = (node, text) => { if (node.textContent !== text) node.textContent = text; };

  function nativePoint(box, view, clientX, clientY) {
    const offset = (value, start, extent, pixels) => Math.min(pixels - 1, Math.max(0, Math.floor((value - start) * pixels / extent)));
    return {
      x: view.x + offset(clientX, box.left, box.width, view.width),
      y: view.y + offset(clientY, box.top, box.height, view.height),
    };
  }

  function cropArea(start, end) {
    return {
      x: Math.min(start.x, end.x), y: Math.min(start.y, end.y),
      width: Math.abs(end.x - start.x) + 1, height: Math.abs(end.y - start.y) + 1,
    };
  }

  function displayWidth(width, height, availableWidth, availableHeight) {
    return Math.max(1, Math.floor(Math.min(availableWidth, availableHeight * width / height)));
  }

  function frameView(frame) {
    return {x: frame.view_x || 0, y: frame.view_y || 0, width: frame.view_width, height: frame.view_height};
  }

  function validRect(rect, width, height) {
    return [rect.x, rect.y, rect.width, rect.height, width, height].every(Number.isSafeInteger) &&
      rect.x >= 0 && rect.y >= 0 && rect.width > 0 && rect.height > 0 &&
      rect.x + rect.width <= width && rect.y + rect.height <= height;
  }

  function sameArea(a, b) {
    return a.x === b.x && a.y === b.y && a.width === b.width && a.height === b.height;
  }

  function imageRect(frame, view) {
    const rect = {x: (frame.x || 0) - view.x, y: (frame.y || 0) - view.y, width: frame.width, height: frame.height};
    if (!validRect(rect, view.width, view.height)) return null;
    if (frame.keyframe && !sameArea(rect, {x: 0, y: 0, width: view.width, height: view.height})) return null;
    return rect;
  }

  // Return the baseline only after the actual decode and draw. A cancelled decode
  // must never resize, paint or acknowledge an older view's canvas.
  async function paintFrame(frame, view, canvas, image, current) {
    const rect = imageRect(frame, view);
    if (!rect || !['png', 'jpeg'].includes(frame.format) || !frame.image) throw new Error('Invalid desktop frame');
    image.src = 'data:image/' + frame.format + ';base64,' + frame.image;
    await image.decode();
    if (!current()) return false;
    if (image.naturalWidth !== frame.pixel_width || image.naturalHeight !== frame.pixel_height) throw new Error('Invalid desktop image size');
    if (frame.keyframe) {
      canvas.width = view.width;
      canvas.height = view.height;
    }
    canvas.getContext('2d', {alpha: false}).drawImage(image, rect.x, rect.y, rect.width, rect.height);
    return true;
  }

  function modifiers(event) {
    return {ctrl: event.ctrlKey, shift: event.shiftKey, alt: event.altKey, meta: event.metaKey};
  }

  function keyChord(event) {
    if (!event.code || event.isComposing || event.repeat || /^(Shift|Control|Alt|Meta)(Left|Right)$/.test(event.code)) return null;
    if (['Tab', 'Escape', 'F5', 'F11', 'F12'].includes(event.code)) return null;
    if ((event.ctrlKey || event.metaKey) && /^(Key[LRNTW]|Digit[0-9]|Equal|Minus)$/.test(event.code)) return null;
    return {kind: 'key', key: event.code, ...modifiers(event)};
  }

  class Viewer {
    constructor(el, call, report, writeMessage, ended) {
      this.el = el;
      this.call = call;
      this.report = report;
      this.writeMessage = writeMessage;
      this.ended = ended;
      this.screen = el('screen');
      this.selection = el('selection');
      this.generation = 0;
      this.queue = [];
      this.screen.addEventListener('keydown', (event) => this.keydown(event));
      this.screen.addEventListener('blur', () => this.releaseSurface());
      this.screen.addEventListener('pointerdown', (event) => this.pointerdown(event));
      this.screen.addEventListener('pointermove', (event) => this.pointermove(event));
      this.screen.addEventListener('pointerup', (event) => this.pointerup(event));
      this.screen.addEventListener('pointercancel', (event) => this.releasePointer(event.pointerId));
      this.screen.addEventListener('lostpointercapture', (event) => this.releasePointer(event.pointerId));
      this.screen.addEventListener('contextmenu', (event) => { if (this.controlling || this.selecting) event.preventDefault(); });
      this.screen.addEventListener('wheel', (event) => this.wheel(event), {passive: false});
      // The active toggle handles its own click. Moving focus to it first
      // would end the mode on blur, then turn it back on for that same click.
      el('control').addEventListener('pointerdown', (event) => { if (this.controlling) event.preventDefault(); });
      el('focus').addEventListener('pointerdown', (event) => { if (this.selecting) event.preventDefault(); });
      el('control').addEventListener('click', () => this.toggleControl());
      el('focus').addEventListener('click', () => this.toggleSelection());
      el('full').addEventListener('click', () => { this.crop = null; this.restart(true); });
      el('pause').addEventListener('click', () => this.pause());
      el('refresh').addEventListener('click', () => this.restart());
      window.addEventListener('blur', () => this.releaseSurface());
      window.addEventListener('resize', () => this.fit());
      new ResizeObserver(() => this.fit()).observe(el('stage'));
    }

    status(text, tone = 'neutral') {
      setText(this.el('status'), text);
      this.el('status').dataset.tone = tone;
    }

    fit() {
      if (this.el('bounds').hidden) return;
      const stage = this.el('stage');
      const height = this.el('expanded').open ? stage.clientHeight : Math.max(192, window.innerHeight - 256);
      const width = displayWidth(this.screen.width, this.screen.height, stage.clientWidth, height);
      const value = width + 'px';
      if (this.screen.style.width !== value) this.screen.style.width = value;
    }

    empty(title, detail) {
      this.el('bounds').hidden = true;
      this.el('empty-title').textContent = title;
      this.el('empty-detail').textContent = detail;
      this.el('empty').hidden = false;
    }

    update(desktop) {
      const previous = this.desktop;
      this.desktop = desktop;
      if (desktop?.desktop_id !== previous?.desktop_id) {
        this.crop = null;
        this.paused = false;
        this.restart(true);
      } else if (desktop && desktop.layout > (this.frame?.layout || previous?.layout || 0)) {
        if (this.crop) this.report('The desktop size changed. Select a new focus region.');
        this.crop = null;
        this.restart(true);
      } else if (desktop) {
        if (!desktop.can_control) this.disarm();
        if (this.ready) this.liveStatus();
        this.controls();
      }
    }

    liveStatus() {
      this.status(this.desktop.authenticated ? 'Live' : 'Signing in', this.desktop.authenticated ? 'positive' : 'warning');
    }

    stop() {
      this.controller?.abort();
      this.generation += 1;
      this.ready = false;
      this.releaseSurface();
      // A release may finish an in-flight drag on its original connection.
      this.queue = this.queue.filter(({args, drag}) => args.kind === 'up' && drag?.pressed);
    }

    clear() {
      this.stop();
      this.frame = null;
      this.screen.width = 1;
      this.screen.height = 1;
      this.el('bounds').hidden = true;
      this.controls();
    }

    restart(clear = false) {
      this.stop();
      this.frame = null;
      this.problem = '';
      if (clear) {
        this.screen.width = 1;
        this.screen.height = 1;
        this.el('bounds').hidden = true;
      }
      if (!this.desktop || document.hidden) { this.controls(); return; }
      if (this.paused) {
        if (this.el('bounds').hidden) this.empty('View paused', 'Resume to load the desktop at its current size.');
        this.status('Paused', 'warning');
        this.controls();
        return;
      }
      this.status(this.desktop.authenticated ? 'Loading display' : 'Signing in');
      if (this.el('bounds').hidden) this.empty('Waiting for the desktop', 'The screen will appear as soon as the server sends graphics.');
      this.controls();
      this.controller = new AbortController();
      this.observe(this.generation, this.controller.signal);
    }

    async observe(generation, signal) {
      const current = () => this.generation === generation;
      const id = this.desktop.desktop_id;
      let idle = false;
      let failed = false;
      while (current()) {
        const started = Date.now();
        try {
          const since = this.frame?.revision || 0;
          const layout = this.frame?.layout || this.crop?.layout || 0;
          // A wider stage needs a new, sharper baseline. A changed width
          // automatically re-bases at the server without an extra round trip.
          const maxWidth = Math.max(320, Math.min(2560, Math.ceil(this.el('stage').clientWidth / 64) * 64));
          const args = {desktop_id: id, layout, since, max_width: maxWidth, wait_ms: idle ? 5000 : 1200};
          if (since) args.baseline = this.frame.baseline;
          if (this.crop) {
            const {x, y, width, height} = this.crop;
            Object.assign(args, {x, y, width, height});
          }
          const frame = await this.call('rdp_observe', args, {signal, timeout: 8000});
          if (!current()) return;
          if (frame.reset) {
            if (this.crop) this.report('The desktop size changed. Select a new focus region.');
            this.crop = null;
            this.restart(true);
            return;
          }
          await this.accept(frame, id, current);
          idle = Boolean(frame.unchanged);
          failed = false;
        } catch (error) {
          if (!current()) return;
          if (['not_found', 'disconnected', 'forbidden', 'session_idle', 'unauthenticated', 'unsupported_op', 'unsupported'].includes(error.code)) {
            this.clear();
            this.ended(error);
            return;
          }
          const hadView = this.ready || !this.el('bounds').hidden;
          this.ready = false;
          this.disarm();
          this.cancelSelection();
          this.queue = this.queue.filter(({args, drag}) => args.kind === 'up' && drag?.pressed);
          this.frame = null;
          this.problem = error.code === 'network' ? 'Cannot reach the Hub' : 'Waiting for display';
          this.status(this.problem, 'warning');
          if (!hadView) this.empty(this.problem, 'The Hub will check again while this viewer is open.');
          this.controls();
          idle = false;
          failed = true;
        }
        await wait(Math.max(failed ? 1500 : frameInterval - (Date.now() - started), 0));
      }
    }

    async accept(frame, id, current) {
      const view = frameView(frame);
      if (frame.desktop_id !== id || !Number.isSafeInteger(frame.layout) || frame.layout < 1 ||
          !Number.isSafeInteger(frame.revision) || frame.revision < 1 || !frame.baseline ||
          !validRect(view, frame.screen_width, frame.screen_height) || frame.screen_width * frame.screen_height > 16777216) {
        throw new Error('Invalid desktop observation');
      }
      const full = {x: 0, y: 0, width: frame.screen_width, height: frame.screen_height};
      if (!sameArea(view, this.crop || full) || this.crop && frame.layout !== this.crop.layout) throw new Error('Unexpected desktop viewport');
      if (frame.keyframe && frame.unchanged) throw new Error('Invalid desktop keyframe');
      if (!frame.keyframe && (!this.frame || frame.layout !== this.frame.layout ||
          frame.revision < this.frame.revision || !sameArea(view, frameView(this.frame)))) {
        throw new Error('Missing matching desktop baseline');
      }
      if (frame.layout < (this.frame?.layout || 0) || frame.revision < (this.frame?.revision || 0) && frame.layout === this.frame?.layout) {
        throw new Error('Stale desktop frame');
      }
      if (this.frame && frame.layout !== this.frame.layout) {
        this.disarm();
        this.cancelSelection();
        this.queue = this.queue.filter(({args, drag}) => args.kind === 'up' && drag?.pressed);
      }
      if (!frame.unchanged && !await paintFrame(frame, view, this.screen, new Image(), current)) return;
      if (!current()) return;
      // Retain geometry and the acknowledgement, never the serialized image.
      this.frame = {
        layout: frame.layout, revision: frame.revision, baseline: frame.baseline,
        screen_width: frame.screen_width, screen_height: frame.screen_height,
        view_x: view.x, view_y: view.y, view_width: view.width, view_height: view.height,
      };
      this.el('empty').hidden = true;
      this.el('bounds').hidden = false;
      this.fit();
      this.ready = true;
      this.problem = '';
      this.liveStatus();
      this.controls();
    }

    pause() {
      this.paused = !this.paused;
      this.restart();
    }

    controls() {
      const desktop = this.desktop;
      const control = Boolean(this.ready && desktop?.can_control && !this.selecting);
      this.el('control').disabled = !control;
      this.el('control').setAttribute('aria-pressed', String(Boolean(this.controlling)));
      setText(this.el('control').querySelector('span'), this.controlling ? 'Release control' : 'Take control');
      this.el('focus').disabled = !this.ready || Boolean(this.crop);
      this.el('focus').setAttribute('aria-pressed', String(Boolean(this.selecting)));
      this.el('full').hidden = !this.crop;
      this.el('keys-open').hidden = !control;
      this.el('refresh').disabled = Boolean(this.paused);
      setText(this.el('pause').querySelector('span'), this.paused ? 'Resume' : 'Pause');
      this.el('geometry').hidden = !this.frame;
      if (this.frame) {
        setText(this.el('geometry'), `${this.frame.view_width} × ${this.frame.view_height}${this.crop ? ' region' : ''}`);
      }
      setText(this.el('view-help'), this.selecting ? 'Drag to select a region, or use arrows to move, Shift with arrows to resize, and Enter to apply.' :
        this.controlling ? 'Mouse and keyboard control active. Press Escape or move focus away to release.' :
        this.paused ? 'Display paused. Resume to refresh and control the desktop.' :
        this.problem ? 'The last view may be out of date. Control is paused until a fresh frame arrives.' :
        this.crop ? 'Fixed screen region. Anything that moves into this area is visible.' :
        this.ready ? (desktop?.can_control ? 'Take control to use your mouse and keyboard here.' : 'View-only access.') : '');
      this.el('bounds').dataset.mode = this.selecting ? 'select' : this.controlling ? 'control' : 'view';
    }

    toggleControl() {
      if (this.controlling) { this.disarm(); return; }
      if (!this.ready || !this.desktop?.can_control || this.selecting) return;
      this.controlling = true;
      this.screen.focus({preventScroll: true});
      this.controls();
    }

    disarm() {
      if (!this.controlling) return;
      this.releasePointer();
      this.controlling = false;
      this.controls();
    }

    releaseSurface() {
      this.releasePointer();
      this.disarm();
      this.cancelSelection();
    }

    toggleSelection() {
      if (this.selecting) { this.cancelSelection(); return; }
      if (!this.ready || this.crop) return;
      this.disarm();
      this.selecting = true;
      this.screen.focus({preventScroll: true});
      this.controls();
    }

    cancelSelection() {
      if (!this.selecting) return;
      this.selecting = false;
      this.releasePointer();
      this.keySelection = null;
      this.drawSelection(null);
      this.controls();
    }

    keydown(event) {
      if (event.code === 'Escape' && (this.selecting || this.controlling)) {
        event.preventDefault();
        if (this.selecting) { this.cancelSelection(); this.el('focus').focus(); }
        else { this.disarm(); this.el('control').focus(); }
        return;
      }
      if (!this.ready || document.activeElement !== this.screen) return;
      if (this.selecting) {
        this.selectionKey(event);
        return;
      }
      if (!this.controlling) return;
      const chord = keyChord(event);
      if (!chord) return;
      event.preventDefault();
      this.enqueue(chord, this.target());
    }

    selectionKey(event) {
      if (event.code === 'Enter' && this.keySelection) {
        event.preventDefault();
        this.applyCrop(this.keySelection);
        this.el('full').focus();
        return;
      }
      const direction = {ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1]}[event.code];
      if (!direction || this.pointer) return;
      event.preventDefault();
      const {width, height} = frameView(this.frame);
      const area = this.keySelection || {
        x: Math.floor(width / 4), y: Math.floor(height / 4), width: Math.floor(width / 2), height: Math.floor(height / 2),
      };
      const [x, y] = direction.map((n) => n * 16);
      const clamp = (value, min, max) => Math.min(max, Math.max(min, value));
      if (event.shiftKey) {
        area.width = clamp(area.width + x, 8, width - area.x);
        area.height = clamp(area.height + y, 8, height - area.y);
      } else {
        area.x = clamp(area.x + x, 0, width - area.width);
        area.y = clamp(area.y + y, 0, height - area.height);
      }
      this.keySelection = area;
      this.drawSelection(area);
    }

    sendKey(key, ctrl, shift) {
      if (!this.ready || !this.desktop?.can_control) return;
      this.enqueue({kind: 'key', key, ctrl, shift}, this.target(), null, this.el('keys-result'));
    }

    target() {
      return {desktop_id: this.desktop.desktop_id, layout: this.frame.layout};
    }

    point(event) {
      return nativePoint(this.screen.getBoundingClientRect(), frameView(this.frame), event.clientX, event.clientY);
    }

    pointerdown(event) {
      if (!this.ready || (!this.selecting && !this.controlling) || this.pointer || !mouseButtons[event.button]) return;
      if (this.selecting && event.button !== 0) return;
      event.preventDefault();
      this.keySelection = null;
      this.screen.focus({preventScroll: true});
      this.screen.setPointerCapture(event.pointerId);
      const start = this.point(event);
      this.pointer = {
        id: event.pointerId, button: mouseButtons[event.button], start, last: start, visualX: event.clientX, visualY: event.clientY,
        selection: Boolean(this.selecting), target: this.target(), pressed: false, dragging: false, modifiers: modifiers(event),
      };
    }

    pointermove(event) {
      if (!this.ready) return;
      const drag = this.pointer;
      if (!drag) {
        if (this.controlling && event.pointerType !== 'touch' && Date.now() >= (this.nextHover || 0)) {
          this.nextHover = Date.now() + 50;
          this.enqueue({kind: 'move', ...this.point(event)}, this.target());
        }
        return;
      }
      if (drag.id !== event.pointerId) return;
      const point = this.point(event);
      if (point.x === drag.last.x && point.y === drag.last.y) return;
      if (drag.selection) {
        drag.last = point;
        this.drawSelection(cropArea(drag.start, point));
        return;
      }
      if (!drag.dragging) {
        if (Math.hypot(event.clientX - drag.visualX, event.clientY - drag.visualY) < 4) return;
        drag.dragging = true;
        this.enqueue({kind: 'down', button: drag.button, ...drag.start}, drag.target, drag);
      }
      drag.last = point;
      this.enqueue({kind: 'move', ...point}, drag.target, drag);
    }

    pointerup(event) {
      const drag = this.pointer;
      if (!this.ready || !drag || drag.id !== event.pointerId) return;
      this.pointer = null;
      const point = this.point(event);
      if (this.screen.hasPointerCapture(drag.id)) this.screen.releasePointerCapture(drag.id);
      if (drag.selection) {
        this.drawSelection(null);
        const area = cropArea(drag.start, point);
        if (area.width < 8 || area.height < 8) { this.report('Drag a larger region of the desktop.'); return; }
        this.applyCrop(area);
      } else if (drag.dragging) {
        this.enqueue({kind: 'up', button: drag.button, ...point}, drag.target, drag);
      } else {
        this.enqueue({kind: 'click', button: drag.button, ...point, ...drag.modifiers}, drag.target);
      }
    }

    applyCrop(area) {
      this.crop = {...area, layout: this.frame.layout};
      this.report('');
      this.restart(true);
    }

    releasePointer(id) {
      const drag = this.pointer;
      if (!drag || id !== undefined && drag.id !== id) return;
      this.pointer = null;
      if (this.screen.hasPointerCapture(drag.id)) this.screen.releasePointerCapture(drag.id);
      if (drag.selection) this.drawSelection(null);
      else if (drag.dragging) this.enqueue({kind: 'up', button: drag.button, ...drag.last}, drag.target, drag, null, true);
    }

    drawSelection(area) {
      this.selection.width = this.screen.width;
      this.selection.height = this.screen.height;
      if (!area) return;
      const context = this.selection.getContext('2d');
      const box = this.screen.getBoundingClientRect();
      context.lineWidth = Math.max(2, 2 * this.screen.width / box.width);
      context.fillStyle = 'rgba(24,207,147,0.28)';
      context.strokeStyle = '#dbfff2';
      context.fillRect(area.x, area.y, area.width, area.height);
      context.strokeRect(area.x, area.y, area.width, area.height);
    }

    wheel(event) {
      if (!this.ready || !this.controlling || event.ctrlKey || !event.deltaY) return;
      event.preventDefault();
      const divisor = event.deltaMode === 0 ? 120 : event.deltaMode === 1 ? 3 : 1;
      const delta = -Math.sign(event.deltaY) * Math.min(10, Math.max(1, Math.round(Math.abs(event.deltaY) / divisor)));
      this.enqueue({kind: 'wheel', delta, ...this.point(event), ...modifiers(event)}, this.target());
    }

    enqueue(args, target, drag, result, cleanup = false) {
      const last = this.queue.at(-1);
      const entry = {args, target, drag, result, cleanup};
      if (args.kind === 'move' && last?.args.kind === 'move' && last.drag === drag) this.queue[this.queue.length - 1] = entry;
      else if (this.queue.length < 24 || args.kind === 'up') this.queue.push(entry);
      else {
        if (args.kind === 'down') drag.dragging = false;
        this.report('Input is busy. Some actions were skipped.');
      }
      if (!this.sending) this.sendQueue();
    }

    async sendQueue() {
      this.sending = true;
      while (this.queue.length) {
        const {args, target, drag, result, cleanup} = this.queue.shift();
        if (drag && args.kind === 'down') drag.pressed = true;
        if (drag && args.kind === 'up') {
          if (!drag.pressed) continue;
          drag.pressed = false;
        }
        let feedback;
        try {
          const options = cleanup ? {write: true, background: true, keepalive: true} : {write: true};
          const response = await this.call('rdp_input', {...args, ...target}, options);
          if (response.outcome === 'delivered') {
            if (result && target.desktop_id === this.desktop?.desktop_id) this.report('Key sent to the desktop.', 'positive', result);
            continue;
          }
          feedback = this.writeMessage(response, 'Input was not sent.');
        } catch (error) {
          feedback = error.code === 'network' ? 'Input delivery is unknown. Check the desktop before sending again.' : error.message;
        }
        // Observe what happened before accepting a new action. Never replay a write.
        if (target.desktop_id === this.desktop?.desktop_id) {
          this.queue = [];
          this.disarm();
          this.restart();
          this.report(feedback, 'danger', result);
        } else {
          this.queue = this.queue.filter((entry) => entry.target.desktop_id !== target.desktop_id);
        }
      }
      this.sending = false;
    }
  }

  if (typeof module !== 'undefined' && module.exports) {
    module.exports = {Viewer, nativePoint, cropArea, displayWidth, imageRect, paintFrame, keyChord};
  } else {
    window.MinionRDPScreen = Viewer;
  }
})();
