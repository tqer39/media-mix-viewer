// In-memory server used by `pnpm dev:mock` and tests. Responses are typed by the
// generated OpenAPI schema, so a contract change that breaks the UI fails typecheck.
import type {
  ApiClient,
  BookDetail,
  BookSettings,
  BookSettingsInput,
  ContinueItem,
  ListFilter,
  ListWindow,
  Page,
  Paged,
  PlaybackPosition,
  PlaybackUpdate,
  PlaybackWork,
  Progress,
  ProgressInput,
  ScanStatus,
  Segment,
  SegmentInput,
  SegmentSplit,
  SeriesDetail,
  SeriesSummary,
} from "./types";
import { ApiError, pageOf } from "./types";

interface MockBook {
  id: string;
  title: string;
  seriesId: string;
  pages: Page[];
}

const PORTRAIT = { width: 1400, height: 2000 };
const LANDSCAPE = { width: 2800, height: 2000 };

function makePages(count: number, landscapeAt: number[]): Page[] {
  return Array.from({ length: count }, (_, index) => ({
    index,
    ...(landscapeAt.includes(index) ? LANDSCAPE : PORTRAIT),
  }));
}

function makeLibrary(): { series: { id: string; title: string }[]; books: MockBook[] } {
  const series = [
    { id: "s1", title: "Sample Series A" },
    { id: "s2", title: "Sample Series B" },
    { id: "s3", title: "Short Stories" },
  ];
  const books: MockBook[] = [
    { id: "b1", title: "Volume 1", seriesId: "s1", pages: makePages(24, [9, 17]) },
    { id: "b2", title: "Volume 2", seriesId: "s1", pages: makePages(21, [6]) },
    // Listed out of order: the series is sorted naturally, so 10 comes after 3.
    { id: "b5", title: "Volume 10", seriesId: "s1", pages: makePages(6, []) },
    { id: "b6", title: "Volume 3", seriesId: "s1", pages: makePages(5, []) },
    { id: "b3", title: "Volume 1", seriesId: "s2", pages: makePages(30, []) },
    { id: "b4", title: "One Shot", seriesId: "s3", pages: makePages(8, [0, 4]) },
  ];
  return { series, books };
}

const HUES = [210, 20, 140, 280, 50, 330];

function pageSvg(book: MockBook, index: number, maxEdge: number): string {
  const p = book.pages[index] ?? { width: PORTRAIT.width, height: PORTRAIT.height };
  const scale = maxEdge / Math.max(p.width, p.height);
  const w = Math.round(p.width * scale);
  const h = Math.round(p.height * scale);
  const hue = HUES[Number(book.id.slice(1)) % HUES.length] ?? 0;
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}">
<rect width="100%" height="100%" fill="hsl(${hue} 40% ${90 - (index % 5) * 6}%)"/>
<rect x="4%" y="4%" width="92%" height="92%" fill="none" stroke="#333" stroke-width="3"/>
<text x="50%" y="50%" font-size="${Math.round(h / 8)}" text-anchor="middle" dominant-baseline="middle" fill="#222">${index + 1}</text>
<text x="50%" y="${h - h / 12}" font-size="${Math.round(h / 28)}" text-anchor="middle" fill="#444">${book.title}</text>
</svg>`;
}

// Generate two seconds of unsigned 8-bit PCM silence without bundled media.
function silentWav() {
  const bytes = new Uint8Array(44 + 16000);
  const view = new DataView(bytes.buffer);
  bytes.set(new TextEncoder().encode("RIFF    WAVEfmt "));
  view.setUint32(4, bytes.length - 8, true);
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, 1, true);
  view.setUint32(24, 8000, true);
  view.setUint32(28, 8000, true);
  view.setUint16(32, 1, true);
  view.setUint16(34, 8, true);
  bytes.set(new TextEncoder().encode("data"), 36);
  view.setUint32(40, 16000, true);
  bytes.fill(128, 44);
  return `data:audio/wav;base64,${btoa(String.fromCharCode(...bytes))}`;
}
export class MockClient implements ApiClient {
  private position: PlaybackPosition = { trackId: "", seconds: 0, revision: "" };
  async listPlayback(): Promise<PlaybackWork[]> {
    return [
      {
        id: "demo",
        title: "再生テスト",
        tracks: [{ id: "silent", name: "無音.wav", mime: "audio/wav" }],
      },
      {
        id: "demo-split",
        title: "ABC123",
        displayTitle: "架空の作品 海辺の一日",
        displaySource: "filename",
        code: "ABC-123",
        parts: { state: "split", count: 2 },
        tracks: [1, 2].map((n) => ({
          id: `demo-split-${n}`,
          name: `ABC-123 架空の作品 海辺の一日 cd${n}.mp4`,
          mime: "video/mp4",
        })),
      },
      {
        id: "demo-closed",
        title: "PQR321",
        displayTitle: "PQR-321",
        displaySource: "filename",
        code: "PQR-321",
        tracks: [{ id: "demo-closed-1", name: "pqr321.mkv", mime: "" }],
      },
    ];
  }
  async getPlayback(workId: string) {
    const work = (await this.listPlayback()).find((w) => w.id === workId);
    if (!work) throw new ApiError(404, "Unknown work");
    return work;
  }
  async playbackUrl(workId: string, trackId: string) {
    const work = await this.getPlayback(workId);
    if (!work.tracks.some((t) => t.id === trackId)) throw new ApiError(404, "Unknown track");
    return silentWav();
  }
  async playbackPosition(workId: string) {
    await this.getPlayback(workId);
    return this.position;
  }
  async putPlaybackPosition(workId: string, position: PlaybackUpdate) {
    await this.getPlayback(workId);
    const { trackId, seconds, revision, base } = position;
    const current = this.position.revision;
    if (current.slice(0, 32) === revision.slice(0, 32) ? revision > current : base === current)
      this.position = { trackId, seconds, revision };
    return this.position;
  }

  private readonly lib = makeLibrary();
  private readonly progress = new Map<string, Progress>();
  private readonly settings = new Map<string, BookSettings>();
  private readonly segs = new Map<string, Segment[]>([
    [
      "b4",
      [
        { id: "g1", title: "Story A", startPage: 0, endPage: 3 },
        { id: "g2", title: "Story B", startPage: 4, endPage: 7 },
      ],
    ],
  ]);
  private nextSegId = 100;

  constructor(private readonly delayMs = 0) {}

  private async wait() {
    if (this.delayMs > 0) await new Promise((r) => setTimeout(r, this.delayMs));
  }

  private book(id: string): MockBook {
    const b = this.lib.books.find((x) => x.id === id);
    if (!b) throw new ApiError(404, "not found");
    return b;
  }

  private summary(b: MockBook) {
    const s = this.lib.series.find((x) => x.id === b.seriesId);
    return {
      id: b.id,
      title: b.title,
      seriesId: b.seriesId,
      seriesTitle: s?.title ?? "",
      pageCount: b.pages.length,
      progress: this.progress.get(b.id) ?? null,
    };
  }

  async listSeries(window?: ListWindow, filter: ListFilter = {}): Promise<Paged<SeriesSummary>> {
    await this.wait();
    const q = filter.q?.toLowerCase() ?? "";
    const all = this.lib.series
      .filter((s) => s.title.toLowerCase().includes(q))
      .map((s) => {
        const books = this.lib.books.filter((b) => b.seriesId === s.id);
        const reading = books
          .flatMap((b) => {
            const progress = this.progress.get(b.id);
            return progress && !progress.completed
              ? [{ id: b.id, title: b.title, pageCount: b.pages.length, progress }]
              : [];
          })
          .sort((a, b) => b.progress.updatedAt.localeCompare(a.progress.updatedAt))[0];
        return {
          id: s.id,
          title: s.title,
          bookCount: books.length,
          coverBookId: books[0]?.id ?? "",
          reading,
        };
      });
    return pageOf(all, null, window);
  }

  async getSeries(id: string): Promise<SeriesDetail> {
    await this.wait();
    const s = this.lib.series.find((x) => x.id === id);
    if (!s) throw new ApiError(404, "not found");
    // Natural order like the server, so "Volume 3" precedes "Volume 10".
    const collator = new Intl.Collator("en", { numeric: true });
    const books = this.lib.books
      .filter((b) => b.seriesId === id)
      .sort((a, b) => collator.compare(a.title, b.title))
      .map((b) => this.summary(b));
    return { id: s.id, title: s.title, books };
  }

  async getBook(id: string): Promise<BookDetail> {
    await this.wait();
    const b = this.book(id);
    return {
      ...this.summary(b),
      pages: b.pages,
      settings: this.settings.get(id) ?? { shift: false, singlePages: [] },
      segments: this.sortedSegments(id),
    };
  }

  async listContinue(): Promise<ContinueItem[]> {
    await this.wait();
    return [...this.progress.entries()]
      .filter(([, p]) => !p.completed)
      .sort(([, a], [, b]) => b.updatedAt.localeCompare(a.updatedAt))
      .map(([id, progress]) => ({ book: this.summary(this.book(id)), progress }));
  }

  async putProgress(bookId: string, input: ProgressInput): Promise<Progress> {
    await this.wait();
    const b = this.book(bookId);
    if (input.page < 0 || input.page >= b.pages.length)
      throw new ApiError(400, "page out of range");
    const before = this.progress.get(bookId);
    if (input.guide && before) return before;
    const { page, completed } = input;
    const record = { page, completed, updatedAt: new Date().toISOString() };
    this.progress.set(bookId, record);
    return record;
  }

  async putSettings(bookId: string, settings: BookSettingsInput): Promise<void> {
    await this.wait();
    const b = this.book(bookId);
    const singlePages = [
      ...new Set(settings.singlePages ?? this.settings.get(bookId)?.singlePages),
    ].sort((x, y) => x - y);
    if (singlePages.some((p) => p < 0 || p >= b.pages.length)) {
      throw new ApiError(400, "invalid single pages");
    }
    // Like a server without page modes until one is chosen.
    this.settings.set(bookId, {
      shift: false,
      ...this.settings.get(bookId),
      ...settings,
      singlePages,
    });
  }

  async pageImage(bookId: string, index: number): Promise<Blob> {
    await this.wait();
    const b = this.book(bookId);
    if (index < 0 || index >= b.pages.length) throw new ApiError(404, "not found");
    return new Blob([pageSvg(b, index, 1600)], { type: "image/svg+xml" });
  }

  private sortedSegments(bookId: string): Segment[] {
    return [...(this.segs.get(bookId) ?? [])].sort((a, b) => a.startPage - b.startPage);
  }

  private checkSegment(bookId: string, input: SegmentInput, exceptId = ""): SegmentInput {
    const b = this.book(bookId);
    const title = input.title.trim();
    if (
      !title ||
      input.startPage < 0 ||
      input.endPage < input.startPage ||
      input.endPage >= b.pages.length
    ) {
      throw new ApiError(400, "invalid segment");
    }
    const clash = (this.segs.get(bookId) ?? []).some(
      (g) => g.id !== exceptId && g.startPage <= input.endPage && g.endPage >= input.startPage,
    );
    if (clash) throw new ApiError(409, "overlap");
    return { ...input, title };
  }

  async listSegments(bookId: string): Promise<Segment[]> {
    await this.wait();
    this.book(bookId);
    return this.sortedSegments(bookId);
  }

  async createSegment(bookId: string, input: SegmentInput): Promise<Segment> {
    await this.wait();
    const ok = this.checkSegment(bookId, input);
    const g = { id: `g${this.nextSegId++}`, ...ok };
    this.segs.set(bookId, [...(this.segs.get(bookId) ?? []), g]);
    return g;
  }

  async updateSegment(bookId: string, segmentId: string, input: SegmentInput): Promise<Segment> {
    await this.wait();
    const list = this.segs.get(bookId) ?? [];
    if (!list.some((g) => g.id === segmentId)) throw new ApiError(404, "not found");
    const ok = this.checkSegment(bookId, input, segmentId);
    const g = { id: segmentId, ...ok };
    this.segs.set(
      bookId,
      list.map((x) => (x.id === segmentId ? g : x)),
    );
    return g;
  }

  async splitSegment(
    bookId: string,
    segmentId: string,
    { title, splitPage, expected }: SegmentSplit,
  ) {
    await this.wait();
    const list = this.segs.get(bookId) ?? [];
    const g = list.find((x) => x.id === segmentId);
    if (!g) throw new ApiError(404, "not found");
    if (
      g.startPage !== expected.startPage ||
      g.endPage !== expected.endPage ||
      g.title !== expected.title
    )
      throw new ApiError(409, "changed");
    if (splitPage <= g.startPage || splitPage > g.endPage || !Number.isInteger(splitPage))
      throw new ApiError(400, "invalid split");
    const tail = this.checkSegment(
      bookId,
      { title, startPage: splitPage, endPage: g.endPage },
      segmentId,
    );
    const parts = [
      { ...g, endPage: splitPage - 1 },
      { ...tail, id: `g${this.nextSegId++}` },
    ];
    this.segs.set(
      bookId,
      list.flatMap((x) => (x.id === segmentId ? parts : [x])),
    );
    return parts;
  }
  async deleteSegment(bookId: string, segmentId: string): Promise<void> {
    await this.wait();
    const list = this.segs.get(bookId) ?? [];
    if (!list.some((g) => g.id === segmentId)) throw new ApiError(404, "not found");
    this.segs.set(
      bookId,
      list.filter((g) => g.id !== segmentId),
    );
  }

  private scan: ScanStatus = {
    running: false,
    startedAt: "2026-01-01T00:00:00Z",
    finishedAt: "2026-01-01T00:00:02Z",
    durationMs: 2000,
    seen: 4,
    added: 4,
    updated: 0,
    unchanged: 0,
    removed: 0,
    failed: 0,
    error: null,
  };

  async getScanStatus(): Promise<ScanStatus> {
    await this.wait();
    return this.scan;
  }

  async listMounts() {
    return [];
  }
  async registerMount(): Promise<void> {
    throw new Error("No mock mounts");
  }
  async startScan(): Promise<void> {
    await this.wait();
    const now = new Date().toISOString();
    this.scan = { ...this.scan, running: false, startedAt: now, finishedAt: now, durationMs: 0 };
  }

  async pageThumbnail(bookId: string, index: number): Promise<Blob> {
    await this.wait();
    const b = this.book(bookId);
    if (index < 0 || index >= b.pages.length) throw new ApiError(404, "not found");
    return new Blob([pageSvg(b, index, 360)], { type: "image/svg+xml" });
  }

  async thumbnail(bookId: string): Promise<Blob> {
    await this.wait();
    return new Blob([pageSvg(this.book(bookId), 0, 360)], { type: "image/svg+xml" });
  }
}
