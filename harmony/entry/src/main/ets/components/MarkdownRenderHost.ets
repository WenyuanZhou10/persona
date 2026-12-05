import { util } from '@kit.ArkTS';
import { webview } from '@kit.ArkWeb';
import { image } from '@kit.ImageKit';
import {
  isAllowedMarkdownRenderUrl,
  RENDER_MAX_WIDTH_VP
} from '../core/MarkdownRenderCache';
import type { MarkdownRenderJobSpec } from '../core/MarkdownRenderCache';
import { markdownRenderQueue } from '../platform/MarkdownRenderQueue';
import type { MarkdownRenderOutput } from '../platform/MarkdownRenderQueue';

class MarkdownRenderBridgeHost {
  private readonly onDoneCallback: (payloadJson: string) => void;
  private readonly onErrorCallback: (payloadJson: string) => void;

  constructor(
    onDoneCallback: (payloadJson: string) => void,
    onErrorCallback: (payloadJson: string) => void
  ) {
    this.onDoneCallback = onDoneCallback;
    this.onErrorCallback = onErrorCallback;
  }

  onDone(payloadJson: string): void {
    this.onDoneCallback(payloadJson);
  }

  onError(payloadJson: string): void {
    this.onErrorCallback(payloadJson);
  }
}

interface ActiveRenderCall {
  readonly id: string;
  readonly resolve: (payload: RenderDonePayload) => void;
  readonly reject: (err: Error) => void;
  readonly timer: number;
}

interface RenderDonePayload {
  readonly x: number;
  readonly y: number;
  readonly width: number;
  readonly height: number;
  readonly svgMarkup?: string;
}

function clampInt(val: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, Math.round(val)));
}

/**
 * Offscreen sandboxed ArkWeb host rendering KaTeX math and Mermaid diagrams from bundled
 * `resources/rawfile/render/render.html` with strict URL allowlist and snapshot capture.
 */
@ComponentV2
export struct MarkdownRenderHost {
  @Local private webEpoch: number = 0;

  private controller: webview.WebviewController = new webview.WebviewController();
  private pageReady: boolean = false;
  private jobSeq: number = 0;
  private activeCall: ActiveRenderCall | undefined = undefined;
  private readonly hostWidthVp: number = 720;
  private readonly hostHeightVp: number = 480;

  private readonly executor = async (spec: MarkdownRenderJobSpec): Promise<MarkdownRenderOutput> => {
    return this.executeSpec(spec);
  };

  private readonly bridgeProxy: MarkdownRenderBridgeHost = new MarkdownRenderBridgeHost(
    (rawJson: string): void => this.handleBridgeDone(rawJson),
    (rawJson: string): void => this.handleBridgeError(rawJson)
  );

  aboutToAppear(): void {
    try {
      webview.WebviewController.enableWholeWebPageDrawing();
    } catch (_) {}
    markdownRenderQueue.ensureHostDir(this.getUIContext().getHostContext());
  }

  aboutToDisappear(): void {
    markdownRenderQueue.unregisterExecutor(this.executor);
    this.rejectActiveCall('host_disposed');
    this.pageReady = false;
    try {
      this.controller.stop();
    } catch (_) {}
  }

  private rejectActiveCall(reason: string): void {
    const call = this.activeCall;
    if (!call) return;
    this.activeCall = undefined;
    clearTimeout(call.timer);
    call.reject(new Error(reason));
  }

  private handleBridgeDone(rawJson: string): void {
    const call = this.activeCall;
    if (!call) return;
    try {
      const parsed = JSON.parse(rawJson) as Record<string, Object>;
      if (parsed['id'] !== call.id) return;
      const rect = parsed['rect'];
      if (!Array.isArray(rect) || rect.length < 4) {
        this.rejectActiveCall('render_invalid_rect');
        return;
      }
      const x = Number(rect[0]);
      const y = Number(rect[1]);
      const width = Number(rect[2]);
      const height = Number(rect[3]);
      if (!Number.isFinite(x) || !Number.isFinite(y) || !Number.isFinite(width) || !Number.isFinite(height) ||
        width <= 0 || height <= 0) {
        this.rejectActiveCall('render_empty_box');
        return;
      }
      const svgRaw = parsed['svg'];
      const svgMarkup = typeof svgRaw === 'string' && svgRaw.length > 0 ? svgRaw : undefined;
      this.activeCall = undefined;
      clearTimeout(call.timer);
      call.resolve({ x, y, width, height, svgMarkup });
    } catch (_) {
      this.rejectActiveCall('render_parse_failed');
    }
  }

  private handleBridgeError(rawJson: string): void {
    const call = this.activeCall;
    if (!call) return;
    let message = 'render_failed';
    try {
      const parsed = JSON.parse(rawJson) as Record<string, Object>;
      if (parsed['id'] !== call.id) return;
      if (typeof parsed['error'] === 'string' && (parsed['error'] as string).trim()) {
        message = (parsed['error'] as string).trim();
      }
    } catch (_) {}
    this.rejectActiveCall(message);
  }

  private runRenderScript(spec: MarkdownRenderJobSpec, callId: string): Promise<RenderDonePayload> {
    if (!this.pageReady) return Promise.reject(new Error('renderer_not_ready'));
    return new Promise<RenderDonePayload>((resolve: (res: RenderDonePayload) => void, reject: (err: Error) => void) => {
      this.rejectActiveCall('superseded');
      const timer = setTimeout(() => {
        if (this.activeCall?.id === callId) {
          this.rejectActiveCall('render_timeout');
        }
      }, 8000);
      this.activeCall = { id: callId, resolve, reject, timer };

      const idLit = JSON.stringify(callId);
      const srcLit = JSON.stringify(spec.source);
      const ptsLit = String(Math.max(8, Math.min(72, spec.points)));
      let script = '';
      if (spec.kind === 'mermaid') {
        const darkLit = spec.dark ? 'true' : 'false';
        script = `(async function(){try{var r=await window.renderMermaid(${srcLit},${darkLit},${ptsLit});var el=document.querySelector('#out svg');var svg=el?el.outerHTML:'';window.__personaRender.onDone(JSON.stringify({id:${idLit},rect:r,svg:svg}));}catch(e){window.__personaRender.onError(JSON.stringify({id:${idLit},error:String(e&&e.message||e)}));}})();`;
      } else {
        const displayLit = spec.kind === 'displayMath' ? 'true' : 'false';
        script = `(async function(){try{var r=await window.renderMath(${srcLit},${displayLit},${ptsLit});window.__personaRender.onDone(JSON.stringify({id:${idLit},rect:r}));}catch(e){window.__personaRender.onError(JSON.stringify({id:${idLit},error:String(e&&e.message||e)}));}})();`;
      }
      try {
        this.controller.runJavaScript(script, (err) => {
          if (err && this.activeCall?.id === callId) {
            this.rejectActiveCall(err.message ? 'js_eval_failed:' + err.message : 'js_eval_failed');
          }
        });
      } catch (_) {
        this.rejectActiveCall('js_eval_failed');
      }
    });
  }

  private captureSnapshot(snapshotId: string, snapW: number, snapH: number): Promise<image.PixelMap> {
    return new Promise<image.PixelMap>((resolve: (pm: image.PixelMap) => void, reject: (err: Error) => void) => {
      try {
        this.controller.webPageSnapshot(
          { id: snapshotId, size: { width: snapW, height: snapH } },
          (err, result) => {
            if (err || !result?.status || !result?.imagePixelMap) {
              reject(new Error(err?.message ? 'snapshot_failed:' + err.message : 'snapshot_failed'));
              return;
            }
            resolve(result.imagePixelMap);
          }
        );
      } catch (_) {
        reject(new Error('snapshot_failed'));
      }
    });
  }

  private async executeSpec(spec: MarkdownRenderJobSpec): Promise<MarkdownRenderOutput> {
    const callId = 'job-' + String(++this.jobSeq);
    const done = await this.runRenderScript(spec, callId);
    const clampedW = Math.min(RENDER_MAX_WIDTH_VP, Math.max(1, done.width));
    const clampedH = Math.min(4096, Math.max(1, done.height));
    const snapW = clampInt(done.x + clampedW + 32, 128, 2400);
    const snapH = clampInt(done.y + clampedH + 32, 64, 4200);

    let pixelMap: image.PixelMap | undefined = undefined;
    try {
      pixelMap = await this.captureSnapshot(callId, snapW, snapH);
      const info = await pixelMap.getImageInfo();
      const pxW = Math.max(1, info.size.width);
      const pxH = Math.max(1, info.size.height);
      const scaleX = pxW / snapW;
      const scaleY = pxH / snapH;
      const cropX = clampInt(done.x * scaleX, 0, Math.max(0, pxW - 1));
      const cropY = clampInt(done.y * scaleY, 0, Math.max(0, pxH - 1));
      const cropW = clampInt(clampedW * scaleX, 1, Math.max(1, pxW - cropX));
      const cropH = clampInt(clampedH * scaleY, 1, Math.max(1, pxH - cropY));
      await pixelMap.crop({ x: cropX, y: cropY, size: { width: cropW, height: cropH } });

      const packer = image.createImagePacker();
      let pngBytes: ArrayBuffer;
      try {
        pngBytes = await packer.packToData(pixelMap, { format: 'image/png', quality: 100 });
      } finally {
        try { await packer.release(); } catch (_) {}
      }
      return {
        key: spec.key,
        kind: spec.kind,
        widthVp: clampedW,
        heightVp: clampedH,
        pngBytes,
        svgMarkup: done.svgMarkup
      };
    } finally {
      try { await pixelMap?.release(); } catch (_) {}
      try {
        this.controller.runJavaScript('window.clearOut && window.clearOut();');
      } catch (_) {}
    }
  }

  private handleInterceptRequest(reqUrl: string): WebResourceResponse {
    if (isAllowedMarkdownRenderUrl(reqUrl)) {
      const pass: WebResourceResponse | null = null;
      return pass!;
    }
    const blocked = new WebResourceResponse();
    blocked.setResponseCode(403);
    blocked.setReasonMessage('Forbidden');
    blocked.setResponseData('');
    blocked.setResponseEncoding('utf-8');
    blocked.setResponseMimeType('text/plain');
    blocked.setResponseIsReady(true);
    return blocked;
  }

  build() {
    Column() {
      ForEach([this.webEpoch], (gen: number) => {
        Web({ src: $rawfile('render/render.html'), controller: this.controller, incognitoMode: false })
          .javaScriptAccess(true)
          .fileAccess(false)
          .domStorageAccess(false)
          .databaseAccess(false)
          .geolocationAccess(false)
          .onlineImageAccess(false)
          .blockNetwork(true)
          .multiWindowAccess(false)
          .allowWindowOpenMethod(false)
          .cacheMode(CacheMode.None)
          .backgroundColor(Color.Transparent)
          .javaScriptProxy({
            object: this.bridgeProxy,
            name: '__personaRender',
            methodList: ['onDone', 'onError'],
            controller: this.controller
          })
          .onLoadIntercept((event): boolean => {
            const reqUrl = event?.data?.getRequestUrl() || '';
            return !isAllowedMarkdownRenderUrl(reqUrl);
          })
          .onInterceptRequest((event): WebResourceResponse => {
            const reqUrl = event?.request?.getRequestUrl() || '';
            return this.handleInterceptRequest(reqUrl);
          })
          .onPageEnd((): void => {
            this.pageReady = true;
            markdownRenderQueue.registerExecutor(this.executor);
          })
          .onAlert((event): boolean => {
            event.result.handleCancel();
            return true;
          })
          .onConfirm((event): boolean => {
            event.result.handleCancel();
            return true;
          })
          .onPrompt((event): boolean => {
            event.result.handleCancel();
            return true;
          })
          .onPermissionRequest((event): void => {
            event.request.deny();
          })
          .onRenderExited((): void => {
            this.pageReady = false;
            markdownRenderQueue.unregisterExecutor(this.executor);
            this.rejectActiveCall('web_process_exited');
            this.controller = new webview.WebviewController();
            this.webEpoch++;
          })
          .width(this.hostWidthVp)
          .height(this.hostHeightVp)
          .id('markdown.render.host.web.' + String(gen))
      }, (gen: number) => String(gen))
    }
    .width(this.hostWidthVp)
    .height(this.hostHeightVp)
    .position({ x: -4096, y: -4096 })
    .hitTestBehavior(HitTestMode.None)
    .accessibilityLevel('no')
    .id('markdown.render.host')
  }
}
