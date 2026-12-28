// Friendly names for the schemas in api/openapi.yaml (generated into schema.gen.ts).
import type { components } from "./schema.gen";

export type PlaybackUpdate = components["schemas"]["PlaybackUpdate"];
export type PlaybackPosition = components["schemas"]["PlaybackPosition"];
export type PlaybackWork = components["schemas"]["PlaybackWork"];
type S = components["schemas"];
export type SeriesSummary = S["SeriesSummary"];
export type SeriesDetail = S["SeriesDetail"];
export type BookSummary = S["BookSummary"];
export type BookDetail = S["BookDetail"];
export type Page = S["Page"];
export type BookSettings = S["BookSettings"];
export type BookSettingsInput = S["BookSettingsInput"];
export type PageMode = S["PageMode"];
export type Progress = S["Progress"];
export type ProgressInput = S["ProgressInput"];
export type ContinueItem = S["ContinueItem"];
export type UploadManifest = S["UploadManifest"];
export type UploadResult = S["UploadResult"];
export interface UploadApi {
  begin(mountId: string, input: UploadManifest): Promise<UploadResult>;
  append(mountId: string, uploadId: string, offset: number, chunk: Blob): Promise<UploadResult>;
  /** Returns the book ID if publication already finished. */
  cancel(mountId: string, uploadId: string): Promise<string | undefined>;
}
export type Mount = S["Mount"];
export type LibraryOwner = S["LibraryOwner"];
export type ScanStatus = S["ScanStatus"];
export type Segment = S["Segment"];
export type SegmentSplit = S["SegmentSplit"];
export type SegmentInput = S["SegmentInput"];
export type WorkMeta = S["WorkMeta"];
export type MetaValue = S["MetaValue"];
export type WorkMetaEdit = S["WorkMetaEdit"];
export type Person = S["Person"];
export type SearchSuggestion = S["SearchSuggestion"];
export type ComicInfoJob = S["ComicInfoJob"];
export type Group = S["Group"];
export type TagKind = S["TagKind"];
export type Membership = S["Membership"];
export type SelectedWork = S["SelectedWork"];
export type GroupSelection = S["GroupSelection"];
export type GroupSelectionEdit = S["GroupSelectionEdit"];
export type GroupSelectionResult = S["GroupSelectionResult"];
export type HidePreview = S["HidePreview"];
export type HiddenBook = S["HiddenBook"];
export type VideoInfoItem = S["VideoInfoItem"];
export type VideoInfoPage = S["VideoInfoPage"];
export type VideoInfoChange = S["VideoInfoChange"];
export type VideoInfoJob = S["VideoInfoJob"];
export type VideoInfoTrialGroup = S["VideoInfoTrialGroup"];
export type TrashPreview = S["TrashPreview"];
export type TrashOperation = S["TrashOperation"];
export type TrashList = S["TrashList"];
export type Shelf = S["Shelf"];
export type ShelfFilter = S["ShelfFilter"];
export type ShelfInput = S["ShelfInput"];

/** Search and sort shared by the series and book lists. Empty fields are left out. */
export interface ListFilter {
  q?: string;
  /** "all", "title", "author", "circle", "tag" or a tag kind such as "character". */
  target?: string;
  /** A tag ID. */
  tag?: string;
  author?: string | string[];
  circle?: string | string[];
  genre?: string | string[];
  character?: string | string[];
  series?: string | string[];
  publisher?: string | string[];
  original?: string | string[];
  label?: string | string[];
  fanza?: string | string[];
  read?: S["ReadState"];
  /** Fields that must be empty; "any" is at least one of them. */
  missing?: string | string[];
  sort?: "title" | "author" | "circle" | "path";
  order?: "asc" | "desc";
}

/** Query string for a ListFilter, with a leading "?" or empty. */
export function filterQuery(filter: ListFilter = {}): string {
  const params = new URLSearchParams();
  for (const [k, v] of Object.entries(filter))
    if (v) for (const value of [v].flat()) params.append(k, value);
  const q = params.toString();
  return q ? `?${q}` : "";
}

/** A window of a list: skip `offset` items and return at most `limit`. */
export interface ListWindow {
  offset: number;
  limit: number;
}
/** One page of a list and the size of the whole list. */
export interface Paged<T> {
  items: T[];
  total: number;
}
/**
 * Builds a page from a list response. Servers from before paging ignore the window,
 * send no total and return the whole list, so the page is cut out here instead.
 */
export function pageOf<T>(items: T[], total: string | null, window?: ListWindow): Paged<T> {
  const n = total === null || total === "" ? Number.NaN : Number(total);
  if (Number.isInteger(n) && n >= 0) return { items, total: n };
  if (!window) return { items, total: items.length };
  return { items: items.slice(window.offset, window.offset + window.limit), total: items.length };
}

/** Everything the UI needs from one server. HTTP and mock implementations exist. */
export type PairingCode = S["PairingCode"];
export type PairingOptions = S["PairingOptions"];
export type Device = S["Device"];
export type DeviceList = S["DeviceList"];
export type NumberFound = S["NumberFound"];
export interface ApiClient {
  imageRevision?(bookId: string): string;
  listPlayback(signal?: AbortSignal): Promise<S["PlaybackWork"][]>;
  getPlayback(workId: string, signal?: AbortSignal): Promise<S["PlaybackWork"]>;
  playbackUrl(workId: string, trackId: string, signal?: AbortSignal): Promise<string>;
  playbackPosition(workId: string, signal?: AbortSignal): Promise<S["PlaybackPosition"]>;
  putPlaybackPosition(
    workId: string,
    position: PlaybackUpdate,
    signal?: AbortSignal,
  ): Promise<PlaybackPosition>;
  /** Without a window the whole list is returned; the filter searches and sorts. */
  listSeries(window?: ListWindow, filter?: ListFilter): Promise<Paged<SeriesSummary>>;
  getSeries(id: string): Promise<SeriesDetail>;
  getBook(id: string): Promise<BookDetail>;
  listContinue(): Promise<ContinueItem[]>;
  /** Answers with the record it made; older servers with nothing. */
  putProgress(
    bookId: string,
    input: ProgressInput,
    opts?: { keepalive?: boolean; signal?: AbortSignal },
  ): Promise<Progress | undefined>;
  putSettings(bookId: string, settings: BookSettingsInput): Promise<void>;
  /** Page images come back as Blobs so the bearer token never has to go in a URL. */
  pageImage(bookId: string, index: number, signal?: AbortSignal): Promise<Blob>;
  thumbnail(bookId: string, signal?: AbortSignal): Promise<Blob>;
  /** One page at thumbnail size. */
  pageThumbnail(bookId: string, index: number, signal?: AbortSignal): Promise<Blob>;
  suggestChapter?(bookId: string, pageIndex: number, signal: AbortSignal): Promise<SegmentInput>;
  listSegments(bookId: string): Promise<Segment[]>;
  createSegment(bookId: string, input: SegmentInput): Promise<Segment>;
  updateSegment(bookId: string, segmentId: string, input: SegmentInput): Promise<Segment>;
  splitSegment(bookId: string, segmentId: string, input: SegmentSplit): Promise<Segment[]>;
  deleteSegment(bookId: string, segmentId: string): Promise<void>;
  getScanStatus(): Promise<ScanStatus>;
  uploads?: UploadApi;
  listMounts(): Promise<Mount[]>;
  registerMount(id: string, enabled: boolean): Promise<void>;
  startScan(id?: string, confirmReplacement?: boolean): Promise<void>;
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    /** Tells apart refusals with the same status, where the server does. */
    readonly code?: string,
  ) {
    super(message);
  }
}
