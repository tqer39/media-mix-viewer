// Friendly names for the schemas in api/openapi.yaml (generated into schema.gen.ts).
import type { components } from "./schema.gen";

type S = components["schemas"];
export type SeriesSummary = S["SeriesSummary"];
export type SeriesDetail = S["SeriesDetail"];
export type BookSummary = S["BookSummary"];
export type BookDetail = S["BookDetail"];
export type Page = S["Page"];
export type BookSettings = S["BookSettings"];
export type Progress = S["Progress"];
export type ProgressInput = S["ProgressInput"];
export type ContinueItem = S["ContinueItem"];

/** Everything the UI needs from one server. HTTP and mock implementations exist. */
export interface ApiClient {
  listSeries(): Promise<SeriesSummary[]>;
  getSeries(id: string): Promise<SeriesDetail>;
  getBook(id: string): Promise<BookDetail>;
  listContinue(): Promise<ContinueItem[]>;
  putProgress(bookId: string, input: ProgressInput, opts?: { keepalive?: boolean }): Promise<void>;
  putSettings(bookId: string, settings: BookSettings): Promise<void>;
  /** Page images come back as Blobs so the bearer token never has to go in a URL. */
  pageImage(bookId: string, index: number, signal?: AbortSignal): Promise<Blob>;
  thumbnail(bookId: string, signal?: AbortSignal): Promise<Blob>;
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}
