import { isOwnToken, setDevicesStopped } from "../deviceState";
import type { components, paths } from "./schema.gen";
import {
  type ApiClient,
  ApiError,
  type BookDetail,
  type BookSettingsInput,
  type ComicInfoJob,
  type ContinueItem,
  filterQuery,
  type GroupSelection,
  type GroupSelectionEdit,
  type GroupSelectionResult,
  type HiddenBook,
  type HidePreview,
  type LibraryOwner,
  type ListFilter,
  type ListWindow,
  type Mount,
  type Paged,
  type PlaybackPosition,
  type PlaybackUpdate,
  type PlaybackWork,
  type Progress,
  type ProgressInput,
  pageOf,
  type ScanStatus,
  type SearchSuggestion,
  type Segment,
  type SegmentInput,
  type SegmentSplit,
  type SelectedWork,
  type SeriesDetail,
  type SeriesSummary,
  type Shelf,
  type ShelfInput,
  type TrashList,
  type TrashOperation,
  type TrashPreview,
  type UploadApi,
  type VideoInfoChange,
  type VideoInfoItem,
  type VideoInfoJob,
  type VideoInfoPage,
  type VideoInfoTrialGroup,
  type WorkMeta,
  type WorkMetaEdit,
} from "./types";

type Path = keyof paths;

/** Talks to one server over HTTP. `baseUrl` is "" for the server that served the UI. */
export class HttpClient implements ApiClient {
  constructor(
    private readonly baseUrl: string,
    private token: string,
    /** Trying a token out must not carry it on to another address or path. */
    private readonly redirect: "follow" | "error" = "follow",
  ) {}

  private readonly lifetime = new AbortController();
  dispose() {
    this.token = "";
    this.lifetime.abort();
  }
  private async request(
    path: Path,
    params: Record<string, string | number>,
    init: RequestInit = {},
    query = "",
    acceptedStatus?: number,
  ): Promise<Response> {
    const url = path.replace(/\{(\w+)\}/g, (_, k: string) =>
      encodeURIComponent(String(params[k] ?? "")),
    );
    const revision = typeof params.bookId === "string" && this.revisions.get(params.bookId);
    if (revision && path.startsWith("/api/v1/books/{bookId}/") && init.method) {
      query += `${query ? "&" : "?"}pageRevision=${encodeURIComponent(revision)}`;
    }
    if (this.redirect === "error") init = { ...init, redirect: "error" };
    const lifetime = this.lifetime.signal;
    lifetime.throwIfAborted();
    const signal = init.signal ? AbortSignal.any([lifetime, init.signal]) : lifetime;
    let destination = this.baseUrl.replace(/\/$/, "") + url + query;
    // A device's own token is sent, like any administrator's, only where nobody can read it.
    const own = isOwnToken(this.token);
    if (
      own ||
      path.startsWith("/api/v1/admin/") ||
      path.endsWith("/metadata-grant") ||
      path === "/api/v1/works/{workId}/links/{targetId}"
    ) {
      const endpoint = new URL(destination, document.baseURI);
      const loopback =
        ["localhost", "[::1]"].includes(endpoint.hostname) ||
        /^127(?:\.\d{1,3}){3}$/.test(endpoint.hostname);
      if (endpoint.protocol !== "https:" && !(endpoint.protocol === "http:" && loopback)) {
        throw new ApiError(
          426,
          own
            ? "この端末のトークンは、HTTPS の接続先でだけ使えます。"
            : "管理用の接続先には HTTPS を指定してください。",
        );
      }
      destination = endpoint.href;
      init = { ...init, redirect: "error" };
    }
    // One-time codes and the token they yield must not follow a redirect elsewhere.
    if (path.startsWith("/api/v1/pairing")) init = { ...init, redirect: "error" };
    const headers = new Headers(init.headers);
    if (this.token) headers.set("Authorization", `Bearer ${this.token}`);
    const res = await fetch(destination, { ...init, headers, signal });
    if (own && res.ok) setDevicesStopped(false);
    if (own && res.status === 503) {
      const body = await res
        .clone()
        .json()
        .catch(() => undefined);
      if (/^(device connections are stopped|the list of devices)/.test(body?.error))
        setDevicesStopped(true);
    }
    if (!res.ok && res.status !== acceptedStatus)
      throw new ApiError(res.status, `${init.method ?? "GET"} ${url}: ${res.status}`);
    return res;
  }

  private async json<T>(path: Path, params: Record<string, string> = {}): Promise<T> {
    return (await this.request(path, params)).json() as Promise<T>;
  }

  private async page<T>(
    path: Path,
    params: Record<string, string>,
    window?: ListWindow,
    filter?: ListFilter,
  ): Promise<Paged<T>> {
    const query = new URLSearchParams(filterQuery(filter));
    if (window) {
      query.set("offset", String(window.offset));
      query.set("limit", String(window.limit));
    }
    const res = await this.request(path, params, {}, query.size ? `?${query}` : "");
    return pageOf((await res.json()) as T[], res.headers.get("X-Total-Count"), window);
  }

  private async put(
    path: Path,
    bookId: string,
    body: unknown,
    opts: Pick<RequestInit, "keepalive" | "signal"> = {},
  ) {
    return this.request(
      path,
      { bookId },
      {
        method: "PUT",
        body: JSON.stringify(body),
        headers: { "Content-Type": "application/json" },
        keepalive: false,
        ...opts,
      },
    );
  }

  /** `expiresIn` (seconds) shortens the life of the code; earlier servers ignore it. */
  async issuePairing(expiresIn?: number): Promise<components["schemas"]["PairingCode"]> {
    const init: RequestInit = { method: "POST" };
    if (expiresIn !== undefined) {
      init.headers = { "Content-Type": "application/json" };
      init.body = JSON.stringify({ expiresIn });
    }
    return (await this.request("/api/v1/pairing", {}, init)).json();
  }
  async pairingOptions(): Promise<components["schemas"]["PairingOptions"]> {
    return this.json("/api/v1/pairing/options");
  }
  async pairingStatus(pairingId: string) {
    return (
      await this.json<components["schemas"]["PairingStatus"]>("/api/v1/pairing/{pairingId}", {
        pairingId,
      })
    ).status;
  }
  async cancelPairing(pairingId: string) {
    await this.request(
      "/api/v1/pairing/{pairingId}",
      { pairingId },
      { method: "DELETE", keepalive: true },
    );
  }
  private async post<T>(path: Path, body?: unknown, params: Record<string, string> = {}) {
    const init: RequestInit = { method: "POST" };
    if (body !== undefined) {
      init.headers = { "Content-Type": "application/json" };
      init.body = JSON.stringify(body);
    }
    // Withdrawing a number happens while the page is being left.
    if (path === "/api/v1/pairing/requests/cancel") init.keepalive = true;
    const response = await this.request(path, params, init);
    return (response.status === 204 ? undefined : await response.json()) as T;
  }
  /** Whether a device without a token can ask for a number here. Undefined on other servers. */
  async numbersAvailable(): Promise<components["schemas"]["NumbersAvailable"] | undefined> {
    const got = await this.json<components["schemas"]["NumbersAvailable"]>(
      "/api/v1/pairing/requests",
    );
    return typeof got?.available === "boolean" ? got : undefined;
  }
  /** The secret becomes this device's token once an administrator has typed the number. */
  requestNumber() {
    return this.post<components["schemas"]["NumberRequest"]>("/api/v1/pairing/requests", {});
  }
  numberStatus(secret: string) {
    return this.post<components["schemas"]["NumberStatus"]>("/api/v1/pairing/requests/status", {
      secret,
    });
  }
  cancelNumber(secret: string) {
    return this.post<undefined>("/api/v1/pairing/requests/cancel", { secret });
  }
  async lookupNumber(number: string): Promise<components["schemas"]["NumberFound"] | undefined> {
    try {
      return await this.post("/api/v1/admin/pairing/lookup", { number });
    } catch (error) {
      if (error instanceof ApiError && error.status === 404) return undefined;
      throw error;
    }
  }
  approveNumber(
    requestId: string,
    body: { number: string; name: string; role: "viewer" | "admin" },
  ) {
    return this.post<components["schemas"]["Device"]>(
      "/api/v1/admin/pairing/requests/{requestId}/approve",
      body,
      { requestId },
    );
  }
  denyNumber(requestId: string) {
    return this.post<undefined>("/api/v1/admin/pairing/requests/{requestId}/deny", undefined, {
      requestId,
    });
  }
  devices() {
    return this.json<components["schemas"]["DeviceList"]>("/api/v1/admin/devices");
  }
  revokeDevice(deviceId: string, reason: "lost" | "retired") {
    return this.post<components["schemas"]["DevicesCut"]>(
      "/api/v1/admin/devices/{deviceId}/revoke",
      { reason },
      { deviceId },
    );
  }
  /** What this token is. For a new token of a device this is also the first use. */
  ownDevice() {
    return this.json<components["schemas"]["OwnDevice"]>("/api/v1/devices/self");
  }
  /** Ends this device's own connection on the server. */
  async leaveDevice() {
    await this.request(
      "/api/v1/devices/self",
      {},
      { method: "DELETE", keepalive: true, signal: AbortSignal.timeout(10_000) },
    );
  }

  /** Exchanges a one-time code for the viewing token. Needs no token of its own. */
  async claimPairing(code: string): Promise<string> {
    const response = await this.request(
      "/api/v1/pairing/claim",
      {},
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ code }),
      },
    );
    return ((await response.json()) as components["schemas"]["PairingToken"]).token;
  }

  uploads: UploadApi = {
    begin: async (mountId, input) =>
      (
        await this.request(
          "/api/v1/admin/mounts/{mountId}/uploads",
          { mountId },
          {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(input),
          },
        )
      ).json(),
    append: async (mountId, uploadId, offset, chunk) =>
      (
        await this.request(
          "/api/v1/admin/mounts/{mountId}/uploads/{uploadId}",
          { mountId, uploadId },
          { method: "PUT", headers: { "Content-Type": "application/octet-stream" }, body: chunk },
          `?offset=${offset}`,
        )
      ).json(),
    cancel: async (mountId, uploadId) => {
      const response = await this.request(
        "/api/v1/admin/mounts/{mountId}/uploads/{uploadId}",
        { mountId, uploadId },
        { method: "DELETE" },
        "",
        409,
      );
      if (response.status === 204) return undefined;
      const result = await response.json();
      if (
        response.status !== 409 ||
        result?.id !== uploadId ||
        typeof result.bookId !== "string" ||
        !result.bookId
      ) {
        throw new ApiError(response.status, "Unexpected cancellation response");
      }
      return result.bookId;
    },
  };

  async listPlayback(signal?: AbortSignal): Promise<PlaybackWork[]> {
    return (await this.request("/api/v1/playback", {}, { signal })).json();
  }
  async getPlayback(workId: string, signal?: AbortSignal): Promise<PlaybackWork> {
    return (await this.request("/api/v1/playback/{workId}", { workId }, { signal })).json();
  }
  async playbackUrl(workId: string, trackId: string, signal?: AbortSignal): Promise<string> {
    const response = await this.request(
      "/api/v1/playback/{workId}/{trackId}/ticket",
      { workId, trackId },
      { method: "POST", signal },
    );
    const ticket = (await response.json()) as components["schemas"]["PlaybackTicket"];
    return this.baseUrl.replace(/\/$/, "") + ticket.url;
  }
  async playbackPosition(workId: string, signal?: AbortSignal): Promise<PlaybackPosition> {
    return (
      await this.request("/api/v1/playback/{workId}/position", { workId }, { signal })
    ).json();
  }
  async putPlaybackPosition(
    workId: string,
    position: PlaybackUpdate,
    signal?: AbortSignal,
  ): Promise<PlaybackPosition> {
    const response = await this.request(
      "/api/v1/playback/{workId}/position",
      { workId },
      {
        method: "PUT",
        signal,
        body: JSON.stringify(position),
        headers: { "Content-Type": "application/json" },
        keepalive: true,
      },
    );
    return response.json();
  }
  listSeries(window?: ListWindow, filter?: ListFilter) {
    return this.page<SeriesSummary>("/api/v1/series", {}, window, filter);
  }
  /** Without a window the first 500 matching books are returned. */
  searchBooks(filter: ListFilter, window?: ListWindow) {
    return this.page<components["schemas"]["BookSummary"]>("/api/v1/books", {}, window, filter);
  }
  async listFacets(
    field:
      | "author"
      | "circle"
      | "genre"
      | "character"
      | "series"
      | "publisher"
      | "label"
      | "original"
      | "fanza",
    q: string,
    offset: number,
    limit: number,
    rank?: "recent" | "total",
    signal?: AbortSignal,
  ): Promise<components["schemas"]["Person"][]> {
    const query = new URLSearchParams({ field, q, offset: String(offset), limit: String(limit) });
    if (rank) query.set("rank", rank);
    return (await this.request("/api/v1/facets", {}, { signal }, `?${query}`)).json();
  }
  /** Names to choose while typing. Servers from before this answer 404. */
  async searchSuggestions(
    q: string,
    target: string,
    signal?: AbortSignal,
  ): Promise<SearchSuggestion[]> {
    const query = new URLSearchParams({ q, target });
    return (await this.request("/api/v1/search-suggestions", {}, { signal }, `?${query}`)).json();
  }
  async listPeople(role: "author" | "circle"): Promise<components["schemas"]["Person"][]> {
    return (
      await this.request("/api/v1/people", {}, {}, `?${new URLSearchParams({ role })}`)
    ).json();
  }
  async suggestions(
    workId: string,
    segmentId: string,
  ): Promise<components["schemas"]["Suggestions"]> {
    const res = await this.request(
      "/api/v1/admin/works/{workId}/suggestions",
      { workId },
      {},
      segmentId ? `?segmentId=${encodeURIComponent(segmentId)}` : "",
    );
    return res.json();
  }
  async decideSuggestions(workId: string, decision: components["schemas"]["SuggestionDecision"]) {
    await this.request(
      "/api/v1/admin/works/{workId}/suggestions",
      { workId },
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(decision),
      },
    );
  }
  workMemberships(workId: string) {
    return this.json<components["schemas"]["Membership"][]>("/api/v1/works/{workId}/groups", {
      workId,
    });
  }
  async editWorkMetadata(workId: string, edit: WorkMetaEdit): Promise<WorkMeta> {
    const res = await this.request(
      "/api/v1/admin/works/{workId}/metadata",
      { workId },
      {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(edit),
      },
    );
    return res.json();
  }
  async metadataTargets(
    offset: number,
    limit: number,
  ): Promise<components["schemas"]["MetadataTargets"]> {
    const response = await this.request(
      "/api/v1/admin/metadata-targets",
      {},
      {},
      `?offset=${offset}&limit=${limit}`,
    );
    return response.json();
  }
  reviewMetadata(workId: string) {
    return this.json<components["schemas"]["MetadataReview"]>(
      "/api/v1/admin/works/{workId}/metadata-proposals",
      { workId },
    );
  }
  async grantMetadata(
    workId: string,
    scope: components["schemas"]["MetadataScope"],
  ): Promise<components["schemas"]["MetadataToken"]> {
    const res = await this.request(
      "/api/v1/works/{workId}/metadata-grant",
      { workId },
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(scope),
      },
    );
    return res.json();
  }
  async revokeMetadata(workId: string) {
    await this.request("/api/v1/works/{workId}/metadata-grant", { workId }, { method: "DELETE" });
  }
  async decideMetadata(
    workId: string,
    id: string,
    accept: boolean,
    decision: components["schemas"]["MetadataDecision"],
  ) {
    await this.request(
      accept
        ? "/api/v1/admin/works/{workId}/metadata-proposals/{id}/accept"
        : "/api/v1/admin/works/{workId}/metadata-proposals/{id}/reject",
      { workId, id },
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(decision),
      },
    );
  }
  comicInfoJob() {
    return this.json<ComicInfoJob>("/api/v1/admin/metadata/comicinfo");
  }
  async controlComicInfoJob(start: boolean) {
    await this.request(
      "/api/v1/admin/metadata/comicinfo",
      {},
      { method: start ? "POST" : "DELETE" },
      "",
      start ? 409 : undefined,
    );
  }
  /** Sends a change about information next to videos. A 409 says by its code why nothing changed. */
  private async videoInfoRequest(path: Path, method: string, body?: unknown, infoId = "") {
    const res = await this.request(
      path,
      { infoId },
      {
        method,
        ...(body !== undefined && {
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(body),
        }),
      },
      "",
      409,
    );
    if (res.status !== 409) return res;
    const answer = await res.json().catch(() => undefined);
    throw new ApiError(409, "conflict", answer?.code);
  }
  private async videoInfoChange(path: Path, body: unknown, infoId?: string) {
    const res = await this.videoInfoRequest(path, "POST", body, infoId);
    return (await res.json()) as VideoInfoChange;
  }
  async videoInfo(view: string, offset: number, limit: number): Promise<VideoInfoPage> {
    const query = `?view=${view}&offset=${offset}&limit=${limit}`;
    return (await this.request("/api/v1/admin/video-info", {}, {}, query)).json();
  }
  /** All of them or none. `each`: a person ticked every one by itself. */
  acceptVideoInfos(items: VideoInfoItem[], number: number, each: boolean) {
    return this.videoInfoChange("/api/v1/admin/video-info/accept", {
      items: items.map(({ id, version }) => ({ id, version, each })),
      number,
    });
  }
  acceptVideoInfo(id: string, version: string, number: number) {
    const path = "/api/v1/admin/video-info/{infoId}/accept";
    return this.videoInfoChange(path, { version, number }, id);
  }
  rejectVideoInfo(id: string, version: string) {
    return this.videoInfoChange("/api/v1/admin/video-info/{infoId}/reject", { version }, id);
  }
  /** `wrong`: it was about another work, which also stops accepting together. */
  removeVideoInfo(id: string, version: string, wrong: boolean) {
    return this.videoInfoChange("/api/v1/admin/video-info/{infoId}/remove", { version, wrong }, id);
  }
  undoVideoInfo(id: string, version: string) {
    return this.videoInfoChange("/api/v1/admin/video-info/{infoId}/undo", { version }, id);
  }
  async resumeVideoInfo(number: number) {
    await this.videoInfoRequest("/api/v1/admin/video-info/resume", "POST", { number });
  }
  async setVideoInfoScope(all: boolean) {
    await this.videoInfoRequest("/api/v1/admin/video-info/scope", "PUT", { all });
  }
  videoInfoTrial() {
    return this.json<VideoInfoTrialGroup[]>("/api/v1/admin/video-info/trial");
  }
  async chooseVideoInfoTrial(items: VideoInfoItem[]) {
    await this.videoInfoRequest("/api/v1/admin/video-info/trial", "PUT", {
      items: items.map(({ id, version }) => ({ id, version })),
    });
  }
  videoInfoJob() {
    return this.json<VideoInfoJob>("/api/v1/admin/video-info/read");
  }
  async controlVideoInfoJob(start: boolean) {
    await this.videoInfoRequest("/api/v1/admin/video-info/read", start ? "POST" : "DELETE");
  }
  async videoInfoCover(infoId: string, signal?: AbortSignal) {
    const path = "/api/v1/admin/video-info/{infoId}/cover";
    return (await this.request(path, { infoId }, { signal, cache: "no-store" })).blob();
  }
  /** The browser may keep this one, and asks the server every time whether it still holds. */
  async playbackCover(workId: string, signal?: AbortSignal) {
    const path = "/api/v1/playback/{workId}/cover";
    return (await this.request(path, { workId }, { signal, cache: "no-cache" })).blob();
  }
  getSeries(id: string) {
    return this.json<SeriesDetail>("/api/v1/series/{seriesId}", { seriesId: id });
  }
  private readonly revisions = new Map<string, string>();
  imageRevision(id: string) {
    return this.revisions.get(id) ?? "";
  }
  async getBook(id: string) {
    const book = await this.json<BookDetail>("/api/v1/books/{bookId}", { bookId: id });
    if (book.pageRevision) this.revisions.set(id, book.pageRevision);
    else this.revisions.delete(id);
    return book;
  }
  async editPages(bookId: string, input: components["schemas"]["PageAction"]) {
    await this.request(
      "/api/v1/admin/books/{bookId}/pages",
      { bookId },
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(input),
      },
    );
  }
  listContinue() {
    return this.json<ContinueItem[]>("/api/v1/continue");
  }
  async putProgress(
    bookId: string,
    input: ProgressInput,
    opts: { keepalive?: boolean; signal?: AbortSignal } = {},
  ): Promise<Progress | undefined> {
    const res = await this.put("/api/v1/books/{bookId}/progress", bookId, input, opts);
    // It is saved, also without a body (an older server) and when that does not arrive.
    return res.json().catch(() => undefined);
  }
  async putSettings(bookId: string, settings: BookSettingsInput) {
    await this.put("/api/v1/books/{bookId}/settings", bookId, settings);
  }
  async pageImage(bookId: string, index: number, signal?: AbortSignal) {
    const res = await this.request(
      "/api/v1/books/{bookId}/pages/{pageIndex}",
      { bookId, pageIndex: index },
      { signal, cache: "no-store" },
    );
    return res.blob();
  }
  async suggestChapter(bookId: string, pageIndex: number, signal: AbortSignal) {
    return (
      await this.request(
        "/api/v1/books/{bookId}/chapter-suggestion/{pageIndex}",
        { bookId, pageIndex },
        { signal },
      )
    ).json() as Promise<SegmentInput>;
  }
  listSegments(bookId: string) {
    return this.json<Segment[]>("/api/v1/books/{bookId}/segments", { bookId });
  }
  async createSegment(bookId: string, input: SegmentInput) {
    const res = await this.request(
      "/api/v1/books/{bookId}/segments",
      { bookId },
      {
        method: "POST",
        body: JSON.stringify(input),
        headers: { "Content-Type": "application/json" },
      },
    );
    return (await res.json()) as Segment;
  }
  async updateSegment(bookId: string, segmentId: string, input: SegmentInput) {
    const res = await this.request(
      "/api/v1/books/{bookId}/segments/{segmentId}",
      { bookId, segmentId },
      {
        method: "PUT",
        body: JSON.stringify(input),
        headers: { "Content-Type": "application/json" },
      },
    );
    return (await res.json()) as Segment;
  }
  async splitSegment(bookId: string, segmentId: string, input: SegmentSplit) {
    const res = await this.request(
      "/api/v1/books/{bookId}/segments/{segmentId}/split",
      { bookId, segmentId },
      {
        method: "POST",
        body: JSON.stringify(input),
        headers: { "Content-Type": "application/json" },
      },
    );
    return (await res.json()) as Segment[];
  }
  async deleteSegment(bookId: string, segmentId: string) {
    await this.request(
      "/api/v1/books/{bookId}/segments/{segmentId}",
      { bookId, segmentId },
      { method: "DELETE" },
    );
  }
  links(workId: string) {
    return this.json<components["schemas"]["WorkLinks"]>("/api/v1/works/{workId}/links", {
      workId,
    });
  }
  async candidates(
    workId: string,
    q: string,
    kind: string,
    signal: AbortSignal,
  ): Promise<components["schemas"]["LinkedWork"][]> {
    return (
      await this.request(
        "/api/v1/works/{workId}/candidates",
        { workId },
        { signal },
        `?${new URLSearchParams({ q, kind })}`,
      )
    ).json();
  }
  async editSource(workId: string, sourceId: string, url?: string) {
    await this.request(
      sourceId
        ? "/api/v1/admin/works/{workId}/sources/{sourceId}"
        : "/api/v1/admin/works/{workId}/sources",
      { workId, sourceId },
      url === undefined
        ? { method: "DELETE" }
        : {
            method: sourceId ? "PUT" : "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ url } satisfies components["schemas"]["SourceInput"]),
          },
    );
  }
  async editLink(workId: string, targetId: string, add: boolean) {
    await this.request(
      "/api/v1/works/{workId}/links/{targetId}",
      { workId, targetId },
      { method: add ? "PUT" : "DELETE" },
    );
  }
  async forgetFrequency(field: string, value: string) {
    await this.request(
      "/api/v1/reading-frequency/forget",
      {},
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ field, value }),
      },
    );
  }
  async clearFrequency() {
    await this.request("/api/v1/reading-frequency", {}, { method: "DELETE" });
  }
  listShelves() {
    return this.json<Shelf[]>("/api/v1/shelves");
  }
  /** Creates a shelf, or changes the given parts of the one with this ID. */
  async saveShelf(input: ShelfInput, shelfId?: string): Promise<Shelf> {
    const res = await this.request(
      shelfId ? "/api/v1/shelves/{shelfId}" : "/api/v1/shelves",
      { shelfId: shelfId ?? "" },
      {
        method: shelfId ? "PUT" : "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(input),
      },
    );
    return res.json();
  }
  /** Refused (409) when the conditions are no longer the ones of this revision. */
  async deleteShelf(shelfId: string, revision = "") {
    await this.request(
      "/api/v1/shelves/{shelfId}",
      { shelfId },
      { method: "DELETE" },
      `?${new URLSearchParams({ revision })}`,
    );
  }
  async orderShelves(from: string[], ids: string[]) {
    await this.request(
      "/api/v1/shelf-order",
      {},
      {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ from, ids }),
      },
    );
  }
  listGroups() {
    return this.json<components["schemas"]["Group"][]>("/api/v1/groups");
  }
  memberships(bookId: string) {
    return this.json<components["schemas"]["Membership"][]>("/api/v1/books/{bookId}/groups", {
      bookId,
    });
  }
  /** The books of a tag or collection, searched and sorted like the library list. */
  groupBooks(groupId: string, window?: ListWindow, filter?: ListFilter) {
    return this.page<components["schemas"]["BookSummary"]>(
      "/api/v1/groups/{groupId}/books",
      { groupId },
      window,
      filter,
    );
  }
  async saveGroup(input: components["schemas"]["GroupInput"], groupId?: string) {
    const res = await this.request(
      groupId ? "/api/v1/groups/{groupId}" : "/api/v1/groups",
      { groupId: groupId ?? "" },
      {
        method: groupId ? "PUT" : "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(
          groupId ? { name: input.name, ...(input.tagKind && { tagKind: input.tagKind }) } : input,
        ),
      },
    );
    return groupId ?? ((await res.json()) as components["schemas"]["Group"]).id;
  }
  tagKinds() {
    return this.json<components["schemas"]["TagKind"][]>("/api/v1/tag-kinds");
  }
  groupPlayback(groupId: string) {
    return this.json<components["schemas"]["PlaybackWork"][]>("/api/v1/groups/{groupId}/playback", {
      groupId,
    });
  }
  private async tagEdit(
    path: "/api/v1/groups/{groupId}/aliases" | "/api/v1/groups/{groupId}/originals",
    groupId: string,
    body: components["schemas"]["TagEdit"],
  ) {
    await this.request(
      path,
      { groupId },
      {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      },
    );
  }
  setAliases(groupId: string, aliases: string[]) {
    return this.tagEdit("/api/v1/groups/{groupId}/aliases", groupId, { aliases });
  }
  setOriginals(groupId: string, originals: string[]) {
    return this.tagEdit("/api/v1/groups/{groupId}/originals", groupId, { originals });
  }
  async mergeTags(groupId: string, into: string) {
    await this.request(
      "/api/v1/groups/{groupId}/merge",
      { groupId },
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ into }),
      },
    );
  }
  async deleteGroup(groupId: string) {
    await this.request("/api/v1/groups/{groupId}", { groupId }, { method: "DELETE" });
  }
  async editMember(groupId: string, input: components["schemas"]["MemberEdit"]) {
    await this.request(
      "/api/v1/groups/{groupId}/books",
      { groupId },
      {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(input),
      },
    );
  }
  private async selectionRequest<T>(
    path:
      | "/api/v1/group-selection"
      | "/api/v1/group-selection/edit"
      | "/api/v1/group-selection/undo",
    body: unknown,
  ): Promise<T> {
    const res = await this.request(
      path,
      {},
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      },
    );
    return res.json();
  }
  groupSelection(items: SelectedWork[]) {
    return this.selectionRequest<GroupSelection>("/api/v1/group-selection", { items });
  }
  editGroupSelection(edit: GroupSelectionEdit) {
    return this.selectionRequest<GroupSelectionResult>("/api/v1/group-selection/edit", edit);
  }
  undoGroupSelection(undo: string) {
    return this.selectionRequest<GroupSelectionResult>("/api/v1/group-selection/undo", { undo });
  }
  private async worksRequest<T>(
    path:
      | "/api/v1/admin/hidden"
      | "/api/v1/admin/hidden/preview"
      | "/api/v1/admin/hidden/restore"
      | "/api/v1/admin/trash"
      | "/api/v1/admin/trash/preview"
      | "/api/v1/admin/trash/restore",
    body: unknown,
  ): Promise<T> {
    const res = await this.request(
      path,
      {},
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      },
      "",
      409,
    );
    if (res.status !== 409) return res.json();
    const answer = await res.json().catch(() => undefined);
    const text = typeof answer?.error === "string" ? answer.error : "conflict";
    throw new ApiError(409, text, answer?.code);
  }
  previewHide(items: SelectedWork[]) {
    return this.worksRequest<HidePreview>("/api/v1/admin/hidden/preview", { items });
  }
  /** All of the volumes `revision` stands for, or none. The code of a 409 may be "editing". */
  hideBooks(items: SelectedWork[], revision: string) {
    return this.worksRequest<{ batch: string; books: number }>("/api/v1/admin/hidden", {
      items,
      revision,
    });
  }
  /** How many are back; those that were not hidden do not count. */
  async restoreHidden(which: { batch: string } | { books: string[] }) {
    const path = "/api/v1/admin/hidden/restore";
    return (await this.worksRequest<{ restored: number }>(path, which)).restored;
  }
  async listHidden(q: string, window: ListWindow): Promise<Paged<HiddenBook>> {
    const query = new URLSearchParams({
      ...(q && { q }),
      offset: String(window.offset),
      limit: String(window.limit),
    });
    const res = await this.request("/api/v1/admin/hidden", {}, {}, `?${query}`);
    return pageOf(await res.json(), res.headers.get("X-Total-Count"), window);
  }
  previewTrash(items: SelectedWork[]) {
    return this.worksRequest<TrashPreview>("/api/v1/admin/trash/preview", { items });
  }
  /**
   * Moves files. `batch` is from the preview: sent twice, it moves nothing twice. A 409 with a
   * code has a message to show; without one the choice has changed.
   */
  trashBooks(items: SelectedWork[], revision: string, batch: string) {
    const body = { items, revision, batch };
    return this.worksRequest<TrashOperation>("/api/v1/admin/trash", body);
  }
  restoreTrash(which: { batch: string } | { numbers: string[] }) {
    return this.worksRequest<TrashOperation>("/api/v1/admin/trash/restore", which);
  }
  async trashOperation(batchId: string): Promise<TrashOperation> {
    const res = await this.request("/api/v1/admin/trash/operations/{batchId}", { batchId });
    return res.json();
  }
  async listTrash(q: string, window: ListWindow): Promise<TrashList> {
    const query = new URLSearchParams({
      ...(q && { q }),
      offset: String(window.offset),
      limit: String(window.limit),
    });
    return (await this.request("/api/v1/admin/trash", {}, {}, `?${query}`)).json();
  }
  getScanStatus() {
    return this.json<ScanStatus>("/api/v1/scan");
  }
  listMounts() {
    return this.json<Mount[]>("/api/v1/admin/mounts");
  }
  /** The same status, on a request of its own that can be given up. */
  async askStatus(signal: AbortSignal): Promise<ScanStatus> {
    // Chrome holds a request back while another for the same address, which it may keep, is open.
    const init: RequestInit = { signal, cache: "no-store" };
    return (await this.request("/api/v1/scan", {}, init)).json();
  }
  libraryOwner() {
    return this.json<LibraryOwner>("/api/v1/admin/library-owner");
  }
  /** The message of a 409 is the server's own, which says why or what to do. */
  async takeOverLibrary(token: string) {
    const response = await this.request(
      "/api/v1/admin/library-owner",
      {},
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ token }),
      },
      "",
      409,
    );
    if (response.status === 409) {
      const body = await response.json().catch(() => undefined);
      throw new ApiError(409, typeof body?.error === "string" ? body.error : "conflict");
    }
  }
  async registerMount(mountId: string, enabled: boolean) {
    await this.request(
      "/api/v1/admin/mounts/{mountId}",
      { mountId },
      {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ enabled }),
      },
    );
  }
  async startScan(mountId?: string, confirmReplacement = false) {
    if (mountId) {
      await this.request(
        "/api/v1/admin/mounts/{mountId}/scan",
        { mountId },
        { method: "POST" },
        confirmReplacement ? "?confirmReplacement=true" : "",
      );
      return;
    }
    await this.request(
      "/api/v1/scan",
      {},
      { method: "POST" },
      confirmReplacement ? "?confirmReplacement=true" : "",
    );
  }
  async pageThumbnail(bookId: string, index: number, signal?: AbortSignal) {
    const res = await this.request(
      "/api/v1/books/{bookId}/pages/{pageIndex}/thumbnail",
      { bookId, pageIndex: index },
      { signal, cache: "no-store" },
    );
    return res.blob();
  }
  async thumbnail(bookId: string, signal?: AbortSignal) {
    const res = await this.request(
      "/api/v1/books/{bookId}/thumbnail",
      { bookId },
      { signal, cache: "no-store" },
    );
    return res.blob();
  }
}
