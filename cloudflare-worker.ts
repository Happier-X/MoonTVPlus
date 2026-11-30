// Cloudflare Workers 自定义入口 —— wrangler.toml 的 main 指向本文件。
//
// OpenNext 生成的 .open-next/worker.js 只导出 fetch，而：
//   * Durable Object 类必须由入口 export 出去才会被注册；
//   * Cloudflare 的定时任务要在入口 export 一个 scheduled。
// 所以这里把 OpenNext 的 fetch 复用过来，再补上上面两样。
//
// 参考：https://opennext.js.org/cloudflare/howtos/custom-worker

// @ts-ignore 构建期由 opennextjs-cloudflare 生成
import openNextWorker from './.open-next/worker.js';
import type { DurableObjectNamespace, ExecutionContext } from './src/worker/cf-runtime';

// 转发 OpenNext 自带的具名导出（DOQueueHandler / DOShardedTagCache / BucketCachePurge）。
// 当前 open-next.config.ts 用的是 dummy 缓存/队列，暂时用不到；但一旦换成真缓存，
// 这些类必须在入口注册，所以这里原样转发。
// @ts-ignore 构建期由 opennextjs-cloudflare 生成
export * from './.open-next/worker.js';

export { WatchRoomHub } from './src/worker/watch-room-hub';

interface Env {
  ASSETS: { fetch(input: URL | Request, init?: RequestInit): Promise<Response> };
  WATCH_ROOM: DurableObjectNamespace;
  CRON_PASSWORD?: string;
  // 站点 APK 的 R2 存储；未绑定或读取失败时回退到 GitHub Release 转发。
  APK_BUCKET?: R2BucketLike;
  [key: string]: unknown;
}

// 只用到 R2 bucket 的 head/get，避免为类型引入额外依赖。
interface R2ObjectLike {
  size: number;
  httpMetadata?: { contentType?: string };
}

interface R2ObjectBodyLike extends R2ObjectLike {
  body: ReadableStream | null;
}

interface R2BucketLike {
  head(key: string): Promise<R2ObjectLike | null>;
  get(
    key: string,
    options?: { range?: { offset: number; length: number } }
  ): Promise<R2ObjectBodyLike | null>;
  put(
    key: string,
    value: ReadableStream | ArrayBuffer | string,
    options?: { httpMetadata?: { contentType?: string; cacheControl?: string } }
  ): Promise<unknown>;
}

// R2 里的候选键，按优先级读；部署时上传的是第 1 个（apk/ 前缀的版本键）
// 与最后一个（latest/ 稳定键）。其余前缀留给手工/历史布局。
const apkKeyCandidates = (version: string) => [
  `apk/moontvplus-phone-${version}-release-signed.apk`,
  `moontvplus-phone-${version}-release-signed.apk`,
  `latest/moontvplus-phone-${version}-release-signed.apk`,
  'latest/moontvplus-phone-latest.apk',
];
const APK_CONTENT_TYPE = 'application/vnd.android.package-archive';

// 'full' 表示 Range 写坏了，按整包直出；'unsatisfiable' 才是 416。
type ParsedRange = 'full' | 'unsatisfiable' | { start: number; end: number };

function parseByteRange(header: string | null, size: number): ParsedRange {
  if (!header) return 'full';
  const match = /^bytes=(\d*)-(\d*)$/.exec(header.trim());
  if (!match) return 'full';
  const startText = match[1];
  const endText = match[2];
  if (!startText && !endText) return 'full';

  let start: number;
  let end: number;
  if (!startText) {
    // bytes=-N：取最后 N 字节。
    const suffix = Number(endText);
    if (!Number.isFinite(suffix) || suffix <= 0) return 'full';
    start = Math.max(0, size - suffix);
    end = size - 1;
  } else {
    start = Number(startText);
    end = endText ? Number(endText) : size - 1;
    if (!Number.isFinite(start) || start < 0) return 'full';
    if (!Number.isFinite(end)) return 'full';
    // 显式给了结束位置却小于起点：语法能读但无意义，按整包直出。
    if (endText && end < start) return 'full';
    if (end > size - 1) end = size - 1;
  }

  if (size <= 0 || start >= size) return 'unsatisfiable';
  return { start, end };
}

async function serveApkFromR2(
  request: Request,
  env: Env,
  version: string
): Promise<Response | null> {
  const bucket = env.APK_BUCKET;
  if (!bucket) return null;

  for (const key of apkKeyCandidates(version)) {
    try {
      const head = await bucket.head(key);
      if (!head) continue;
      console.log('[apk] 命中 R2：' + key);

      const headers = new Headers({
        'Content-Type': head.httpMetadata?.contentType || APK_CONTENT_TYPE,
        'Accept-Ranges': 'bytes',
        // latest 路径的内容随版本变化，不能长缓存。
        'Cache-Control': 'public, max-age=300',
      });

      if (request.method === 'HEAD') {
        headers.set('Content-Length', String(head.size));
        return new Response(null, { status: 200, headers });
      }

      const range = parseByteRange(request.headers.get('Range'), head.size);
      if (range === 'unsatisfiable') {
        return new Response(null, {
          status: 416,
          headers: {
            'Content-Range': `bytes */${head.size}`,
            'Accept-Ranges': 'bytes',
            'Cache-Control': 'public, max-age=300',
          },
        });
      }

      if (range !== 'full') {
        const length = range.end - range.start + 1;
        const object = await bucket.get(key, {
          range: { offset: range.start, length },
        });
        if (!object) continue;
        headers.set('Content-Length', String(length));
        headers.set(
          'Content-Range',
          `bytes ${range.start}-${range.end}/${head.size}`
        );
        return new Response(object.body, { status: 206, headers });
      }

      const object = await bucket.get(key);
      if (!object) continue;
      headers.set('Content-Length', String(object.size));
      return new Response(object.body, { status: 200, headers });
    } catch (error) {
      console.warn(
        '[apk] R2 读取失败，回退到 GitHub 转发：' + key,
        error instanceof Error ? error.message : error
      );
      return null;
    }
  }

  return null;
}

async function serveLatestApk(
  request: Request,
  env: Env,
  url: URL,
  ctx: ExecutionContext
): Promise<Response> {
  if (request.method !== 'GET' && request.method !== 'HEAD') {
    return new Response('Method Not Allowed', { status: 405, headers: { Allow: 'GET, HEAD' } });
  }

  const manifestResponse = await env.ASSETS.fetch(new URL('/downloads/latest.json', url));
  if (!manifestResponse.ok) return new Response('Update manifest unavailable', { status: 503 });
  const manifest = (await manifestResponse.json()) as { version?: string };
  if (!manifest.version || !/^\d+\.\d+\.\d+$/.test(manifest.version)) {
    return new Response('Invalid update manifest', { status: 503 });
  }

  // 优先从 R2 直接出包（国内可直连）；未绑定/未命中/报错才走 GitHub 转发。
  const fromBucket = await serveApkFromR2(request, env, manifest.version);
  if (fromBucket) return fromBucket;
  console.warn(
    '[apk] 未命中 R2，回源 GitHub：client-v' + manifest.version
  );

  const headers = new Headers();
  const range = request.headers.get('Range');
  if (range) headers.set('Range', range);
  headers.set('User-Agent', 'MoonTVPlus-Android-Updater');

  const assetUrl = apkAssetUrl(manifest.version);
  const upstream = await fetch(assetUrl, { method: request.method, headers, redirect: 'follow' });
  const responseHeaders = new Headers(upstream.headers);
  responseHeaders.set('Cache-Control', 'public, max-age=300');

  // 回源成功就顺手把包写进 R2，下次直接命中。
  // 不缓存 Range 请求（那是半截包）；写失败只告警，不影响本次响应。
  if (!range && upstream.ok && env.APK_BUCKET) {
    ctx.waitUntil(cacheApkToR2(env, manifest.version, assetUrl));
  }

  return new Response(upstream.body, { status: upstream.status, headers: responseHeaders });
}

function apkAssetUrl(version: string): string {
  return (
    'https://github.com/Happier-X/MoonTVPlus/releases/download/client-v' + version +
    '/moontvplus-phone-' + version + '-release-signed.apk'
  );
}

// 后台把 GitHub 的包流式写进 R2（不需要任何 token，用 Worker 自己的绑定）。
async function cacheApkToR2(
  env: Env,
  version: string,
  assetUrl: string
): Promise<void> {
  const bucket = env.APK_BUCKET;
  if (!bucket) return;
  const key = apkKeyCandidates(version)[0];
  try {
    if (await bucket.head(key)) return;
    const upstream = await fetch(assetUrl, {
      headers: { 'User-Agent': 'MoonTVPlus-Android-Updater' },
      redirect: 'follow',
    });
    if (!upstream.ok || !upstream.body) {
      console.warn('[apk] 回源失败，跳过 R2 缓存：' + upstream.status);
      return;
    }
    await bucket.put(key, upstream.body, {
      httpMetadata: {
        contentType: upstream.headers.get('content-type') || APK_CONTENT_TYPE,
        cacheControl: 'public, max-age=300',
      },
    });
    console.log('[apk] 已写入 R2：' + key);
  } catch (error) {
    console.warn(
      '[apk] 写入 R2 失败（不影响下载）：' + key,
      error instanceof Error ? error.message : error
    );
  }
}

export default {
  async fetch(request: Request, env: Env, ctx: ExecutionContext): Promise<Response> {
    const url = new URL(request.url);

    // 站点 APK 下载：Cloudflare 静态资产单文件上限 25 MiB，这里从 Release 流式转发。
    // 保持 200/206 直出，避免 302 到 GitHub CDN —— 老版更新器只认站点和 github.com。
    if (url.pathname === '/downloads/moontvplus-phone-latest.apk') {
      return serveLatestApk(request, env, url, ctx);
    }

    // 观影室的 Socket.IO 连接：整体交给 hub DO。
    // 客户端在 internal 模式下连同源 /socket.io（server-config 默认就是 internal），
    // 所以这里在进 Next 之前拦下来。
    if (url.pathname === '/socket.io' || url.pathname.startsWith('/socket.io/')) {
      const id = env.WATCH_ROOM.idFromName('hub');
      return env.WATCH_ROOM.get(id).fetch(request);
    }

    return openNextWorker.fetch(request, env, ctx);
  },

  // 定时任务：直接内部打一次 /api/cron/<password>。
  // wrangler.toml 里 CRON_WAIT_FOR_COMPLETION="true"，路由会等任务跑完再返回，
  // 所以这里 await（不要用 ctx.waitUntil —— 那是"先返回后台继续"的语义）。
  async scheduled(_event: unknown, env: Env, ctx: ExecutionContext): Promise<void> {
    const password = env.CRON_PASSWORD || 'mtvpls';
    const url = new URL(`/api/cron/${password}`, 'https://internal.invalid');
    await openNextWorker.fetch(new Request(url), env, ctx);
  },
};
