import type { common } from '@kit.AbilityKit';
import { preferences } from '@kit.ArkData';
import { pasteboard } from '@kit.BasicServicesKit';
import type { ClientModel } from '../models/ClientModel';
import { ResourceRow, Wire } from '../models/Wire';
import type {
  ClipboardMachineTarget,
  ClipboardOfferBannerState,
  ClipboardPatternKind
} from '../core/ClipboardOffer';
import {
  CLIPBOARD_OFFER_ENABLED_KEY,
  CLIPBOARD_OFFER_LAST_MACHINE_KEY,
  CLIPBOARD_OFFER_PREFS_NAME,
  CLIPBOARD_OFFER_SEEN_COUNT_KEY,
  createClipboardOfferState,
  selectClipboardTarget,
  shouldOfferClipboard
} from '../core/ClipboardOffer';

function safePasteboardCapable(): boolean {
  try {
    return canIUse('SystemCapability.MiscServices.Pasteboard');
  } catch (_) {
    return false;
  }
}

function mapDetectedPatterns(raw: pasteboard.Pattern[]): ClipboardPatternKind[] {
  const out: ClipboardPatternKind[] = [];
  for (const p of raw || []) {
    if (p === pasteboard.Pattern.URL && !out.includes('url')) out.push('url');
    else if (p === pasteboard.Pattern.HTTP_URL && !out.includes('http_url')) out.push('http_url');
    else if (p === pasteboard.Pattern.EMAIL_ADDRESS && !out.includes('email')) out.push('email');
    else if (p === pasteboard.Pattern.NUMBER && !out.includes('number')) out.push('number');
    else if (p === pasteboard.Pattern.FLIGHT_NUMBER && !out.includes('flight_number')) out.push('flight_number');
  }
  return out;
}

function extractClipboardMachines(rows: ResourceRow[]): ClipboardMachineTarget[] {
  const out: ClipboardMachineTarget[] = [];
  for (const row of rows) {
    const data = row.data();
    const id = row.id || Wire.text(data, 'id');
    if (!id) continue;
    const online = Wire.bool(data, 'online') || row.state === 'online' || row.state === 'connected';
    const pending = Wire.bool(data, 'pending') || Wire.bool(data, 'is_pending');
    const clipObj = Wire.object(data, 'clipboard');
    const clipboardUsable = Wire.bool(clipObj, 'usable') || Wire.bool(clipObj, 'enabled');
    out.push({
      id: id,
      name: row.title || Wire.text(data, 'name') || id,
      path: Wire.text(data, 'path') || id,
      online: online,
      pending: pending,
      clipboardUsable: clipboardUsable
    });
  }
  return out;
}

@ObservedV2
export class NativeClipboardOfferWatcher {
  @Trace enabled: boolean = false;
  @Trace activeOffer: ClipboardOfferBannerState | undefined = undefined;
  @Trace busy: boolean = false;
  private context: common.Context | undefined = undefined;
  private seenChangeCount: number | undefined = undefined;
  private lastMachinePath: string = '';
  private away: boolean = true;
  private loaded: boolean = false;
  private checkGeneration: number = 0;

  async initialize(context: common.Context | undefined): Promise<void> {
    this.context = context;
    if (!context) return;
    try {
      const store = await preferences.getPreferences(context, CLIPBOARD_OFFER_PREFS_NAME);
      const rawEnabled = store.getSync(CLIPBOARD_OFFER_ENABLED_KEY, false);
      this.enabled = rawEnabled === true;
      const rawSeen = store.getSync(CLIPBOARD_OFFER_SEEN_COUNT_KEY, -1);
      this.seenChangeCount = typeof rawSeen === 'number' && rawSeen >= 0 ? rawSeen : undefined;
      const rawMachine = store.getSync(CLIPBOARD_OFFER_LAST_MACHINE_KEY, '');
      this.lastMachinePath = typeof rawMachine === 'string' ? rawMachine : '';
      this.loaded = true;
    } catch (_) {
      this.loaded = true;
    }
  }

  async setEnabled(context: common.Context | undefined, next: boolean): Promise<void> {
    if (context) this.context = context;
    this.enabled = next;
    if (!next) this.activeOffer = undefined;
    if (this.context) {
      try {
        const store = await preferences.getPreferences(this.context, CLIPBOARD_OFFER_PREFS_NAME);
        store.putSync(CLIPBOARD_OFFER_ENABLED_KEY, next);
        if (next && safePasteboardCapable()) {
          const nowCount = pasteboard.getSystemPasteboard().getChangeCount();
          this.seenChangeCount = nowCount;
          store.putSync(CLIPBOARD_OFFER_SEEN_COUNT_KEY, nowCount);
        }
        await store.flush();
      } catch (_) { }
    }
  }

  private async persistSeen(count: number): Promise<void> {
    this.seenChangeCount = count;
    if (!this.context) return;
    try {
      const store = await preferences.getPreferences(this.context, CLIPBOARD_OFFER_PREFS_NAME);
      store.putSync(CLIPBOARD_OFFER_SEEN_COUNT_KEY, count);
      await store.flush();
    } catch (_) { }
  }

  private async persistLastMachine(path: string): Promise<void> {
    this.lastMachinePath = path;
    if (!this.context) return;
    try {
      const store = await preferences.getPreferences(this.context, CLIPBOARD_OFFER_PREFS_NAME);
      store.putSync(CLIPBOARD_OFFER_LAST_MACHINE_KEY, path);
      await store.flush();
    } catch (_) { }
  }

  /** Record current pasteboard changeCount when leaving foreground and dismiss any stale offer. */
  onBackground(): void {
    this.away = true;
    this.activeOffer = undefined;
    this.checkGeneration++;
    if (!safePasteboardCapable()) return;
    try {
      const count = pasteboard.getSystemPasteboard().getChangeCount();
      if (count !== this.seenChangeCount) {
        this.persistSeen(count).catch(() => {});
      }
    } catch (_) { }
  }

  /**
   * Called on app foreground return: inspects `changeCount` and `detectPatterns` first
   * (zero privacy dialog unless an actionable pattern changed while away and user taps an action).
   */
  async onForeground(context: common.Context | undefined, model: ClientModel | undefined): Promise<void> {
    if (context && (!this.loaded || this.context !== context)) {
      await this.initialize(context);
    }
    if (!safePasteboardCapable()) {
      this.activeOffer = undefined;
      return;
    }
    const generation = ++this.checkGeneration;
    let board: pasteboard.SystemPasteboard;
    let nowCount: number;
    try {
      board = pasteboard.getSystemPasteboard();
      nowCount = board.getChangeCount();
    } catch (_) {
      this.activeOffer = undefined;
      return;
    }
    if (this.activeOffer && this.activeOffer.changeCount !== nowCount) {
      this.activeOffer = undefined;
    }
    const previousSeen = this.seenChangeCount;
    const wasAway = this.away;
    this.away = false;
    await this.persistSeen(nowCount);

    if (!this.enabled || !wasAway || previousSeen === undefined || previousSeen === nowCount) {
      if (!this.enabled || (this.activeOffer && this.activeOffer.changeCount !== nowCount)) {
        this.activeOffer = undefined;
      }
      return;
    }

    let detected: ClipboardPatternKind[] = [];
    try {
      if (typeof board.detectPatterns === 'function') {
        const wanted: pasteboard.Pattern[] = [
          pasteboard.Pattern.URL,
          pasteboard.Pattern.HTTP_URL,
          pasteboard.Pattern.EMAIL_ADDRESS,
          pasteboard.Pattern.NUMBER,
          pasteboard.Pattern.FLIGHT_NUMBER
        ];
        const matched = await board.detectPatterns(wanted);
        detected = mapDetectedPatterns(matched);
      }
    } catch (_) {
      detected = [];
    }

    if (generation !== this.checkGeneration) return;
    const ok = shouldOfferClipboard({
      enabled: this.enabled,
      away: wasAway,
      seenChangeCount: previousSeen,
      currentChangeCount: nowCount,
      detectedPatterns: detected,
      assistiveActive: false
    });
    if (!ok) {
      this.activeOffer = undefined;
      return;
    }

    const machines = model ? extractClipboardMachines(model.machines) : [];
    const target = selectClipboardTarget(machines, this.lastMachinePath);
    this.activeOffer = createClipboardOfferState(nowCount, detected, target);
  }

  dismiss(): void {
    this.activeOffer = undefined;
  }

  /**
   * Read raw text from pasteboard ONLY after explicit user tap AND ONLY if `changeCount` still
   * matches `expectedChangeCount` so a subsequent sensitive copy (e.g. password) is never exfiltrated.
   */
  async readClipboardTextOnTap(expectedChangeCount?: number): Promise<string> {
    if (!safePasteboardCapable()) return '';
    try {
      const board = pasteboard.getSystemPasteboard();
      if (expectedChangeCount !== undefined && board.getChangeCount() !== expectedChangeCount) {
        this.activeOffer = undefined;
        return '';
      }
      const data = await board.getData();
      const mime = data.getPrimaryMimeType();
      if (!mime || !mime.includes('text')) return '';
      return (data.getPrimaryText() || '').trim();
    } catch (_) {
      return '';
    }
  }

  async sendOfferToMachine(model: ClientModel): Promise<boolean> {
    const offer = this.activeOffer;
    if (!offer || !offer.machineId || this.busy || !model.connected || model.demo) return false;
    this.busy = true;
    try {
      const text = await this.readClipboardTextOnTap(offer.changeCount);
      if (!text) {
        this.activeOffer = undefined;
        return false;
      }
      const repo = model.repo();
      await repo.call(
        '/api/v1/machines/' + encodeURIComponent(offer.machineId) + '/clipboard',
        'PUT',
        Wire.payload(['text'], [text])
      );
      await this.persistLastMachine(offer.machinePath || offer.machineId);
      this.activeOffer = undefined;
      return true;
    } catch (_) {
      return false;
    } finally {
      this.busy = false;
    }
  }

  async insertOfferIntoChat(): Promise<string> {
    const offer = this.activeOffer;
    if (!offer || this.busy) return '';
    this.busy = true;
    try {
      const text = await this.readClipboardTextOnTap(offer.changeCount);
      this.activeOffer = undefined;
      return text;
    } finally {
      this.busy = false;
    }
  }

  resetForTests(): void {
    this.enabled = false;
    this.activeOffer = undefined;
    this.busy = false;
    this.seenChangeCount = undefined;
    this.lastMachinePath = '';
    this.away = true;
    this.loaded = false;
    this.checkGeneration = 0;
  }
}

export const clipboardOfferWatcher: NativeClipboardOfferWatcher = new NativeClipboardOfferWatcher();
