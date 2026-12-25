// Turns wheel and trackpad input into single page turns: one notch or one flick is one
// page, however long the inertia of a trackpad goes on. The device is not guessed; only
// the pauses and the speed of the input count.
//
// Late input is the hard part. When the page or the system is busy, a flick arrives with a
// hole in it, followed by one large event or by many at once. Judged by the size of an event
// that looks like a new flick. The speed over a short time stays the same, so it is used
// here, and a pause in the middle of a flick is checked against the speed before it. Where
// all input comes in large, rare portions, a flick is told by their sizes: they rise, then
// only fall. The notches of a wheel are all the same, or two or three of them in one.

import { useLayoutEffect, useRef } from "preact/hooks";

/** Input needed for one page, in pixels. */
export const STEP_PX = 40;
/** A pause this long starts a new turn. */
export const PAUSE_MS = 60;
/** In the middle of a flick, a pause up to this long may be late input. */
const LATE_MS = 200;
/** The same for the first events of a flick, when there is no speed to compare with yet. */
const LATE_START_MS = 120;
/** Equal steps of at least this size, at most this far apart, are notches: they add up. */
const SMALL_NOTCH_PX = 4;
const SLOW_MS = 500;
/** A flick can only be followed by another one after this long, unless there is a pause. */
const REARM_MS = 250;
/** Another flick: this many times faster than the slowest since the first one's peak … */
const FASTER = 1.6;
/** … and at least this fast (pixels per millisecond). */
const FAST = 1.5;
/** The same notch again, not one event of a stream. */
const NOTCH_MS = 25;
/** Time over which the speed is measured. */
const SPEED_MS = 48;
/** Events closer than this were handed over together. */
const TOGETHER_MS = 4;
/** The inertia of a flick fades at least this fast; what stays larger is a new notch. */
const FADE_MS = 600;
/** How uneven large portions are, as each holds a few events more or less. */
const UNEVEN = 1.2;
/** Late input carries at least this part of what the speed before the pause promised. */
const LATE_PART = 0.4;

/** After the guide to the next volume, or the last page, appears: only input from then on opens it. */
export const EDGE_MS = 600;

export type WheelTurn = "next" | "prev" | null;

/** Feed it every event in order; it answers "next" or "prev" when a page is to be turned. */
export class WheelJudge {
  private last = Number.NEGATIVE_INFINITY;
  private direction = 0;
  private size = 0;
  private sum = 0;
  /** This movement has turned its page; the rest of it is ignored. */
  private turned = false;
  private turnedAt = 0;
  /** Recent input; what came together is one entry. */
  private recent: { time: number; px: number }[] = [];
  /** Events in quick succession so far: a stream, not notches. */
  private stream = 0;
  /** The sizes were not those of notches. */
  private varied = false;
  /** The largest of the rare, large portions of a flick, and whether they fall by now. */
  private top = { time: 0, px: 0 };
  private falling = false;
  private fastest = 0;
  private slowest = 0;
  /** A pause in a stream, until it is known whether the input was only late. */
  private pause: { since: number; until: number; speed: number; px: number } | null = null;

  /** `delta` is in pixels, positive downwards; `time` in milliseconds. */
  feed(time: number, delta: number): WheelTurn {
    if (!delta) return null;
    const px = Math.abs(delta);
    const direction = Math.sign(delta);
    const gap = time - this.last;
    const same = px === this.size;
    const notches = same || px % this.size === 0 || this.size % px === 0;
    // In a flick two events can be the same by chance.
    const again = this.turned && same && px >= STEP_PX && gap >= NOTCH_MS && !this.varied;
    if (direction !== this.direction || again) this.restart();
    else if (gap >= PAUSE_MS) {
      if (!this.turned) {
        // Small notches add up; a finger resting on a trackpad is a stream, or uneven.
        const slow = same && px >= SMALL_NOTCH_PX && gap < SLOW_MS;
        if (!slow || this.stream || this.varied) this.restart();
      } else if (gap >= LATE_MS) this.restart();
      else if (this.stream < 3) {
        if (this.portion(time, px, gap, notches)) this.varied = true;
        else this.restart();
      } else if (this.newNotch(time, px)) this.restart();
      else this.pause = { since: this.last, until: time, speed: this.speed(), px: 0 };
    } else if (!notches) this.varied = true;
    this.stream = gap < NOTCH_MS ? this.stream + 1 : this.stream;
    this.last = time;
    this.direction = direction;
    this.size = px;

    if (this.pause && time - this.pause.until >= TOGETHER_MS) {
      const { since, until, speed, px: came } = this.pause;
      // A new flick starts slowly; late input brings all that was missing.
      if (came < speed * (until - since) * LATE_PART) {
        this.restart();
        this.sum = came;
      }
      this.pause = null;
    }
    if (this.pause) this.pause.px += px;

    if (this.turned) {
      // What came together counts as a whole, so the speed is read once it is complete.
      const complete = time - (this.recent[this.recent.length - 1]?.time ?? time) >= TOGETHER_MS;
      const flicked = !this.pause && complete && this.flickedAgain(time);
      this.remember(time, px);
      if (!flicked) return null;
      this.restart();
      this.sum = STEP_PX;
    }
    this.remember(time, px);
    this.sum += px;
    if (this.sum < STEP_PX) return null;
    this.turned = true;
    this.turnedAt = time;
    this.top = { time, px };
    this.fastest = 0;
    return direction > 0 ? "next" : "prev";
  }

  /** Takes note of input that must not turn a page, so what follows it does not either. */
  ignore(time: number, delta: number): void {
    if (!delta) return;
    this.feed(time, delta);
    if (this.turned) return;
    this.turned = true;
    this.turnedAt = time;
    this.fastest = 0;
  }

  /** Sideways movement in between: neither a page nor a pause. */
  skip(time: number): void {
    if (time - this.last < PAUSE_MS) this.last = time;
  }

  /** After the peak a flick only slows down, so this much at once is not the rest of it. */
  private newNotch(time: number, px: number): boolean {
    const rest = this.speed() * (time - this.last);
    return px >= STEP_PX && time - this.turnedAt >= REARM_MS && px > rest * 2.5;
  }

  /** True for the next large portion of the same flick, false for a new movement. */
  private portion(time: number, px: number, gap: number, notches: boolean): boolean {
    if (notches && !this.varied) return false;
    if (px < STEP_PX) return true;
    if (gap >= LATE_START_MS) return false;
    const { px: top, time: since } = this.top;
    if (px > top) {
      // Only the start of a flick rises.
      this.top = { time, px };
      return !this.falling && time - this.turnedAt < REARM_MS;
    }
    this.falling = true;
    return px <= top * UNEVEN * Math.exp((since - time) / FADE_MS);
  }

  private restart(): void {
    this.sum = 0;
    this.turned = false;
    this.recent = [];
    this.stream = 0;
    this.varied = false;
    this.falling = false;
    this.pause = null;
  }

  private remember(time: number, px: number): void {
    const latest = this.recent[this.recent.length - 1];
    if (latest && time - latest.time < TOGETHER_MS) latest.px += px;
    else this.recent.push({ time, px });
    while (this.recent[1] && this.recent.length > 2 && time - this.recent[1].time >= SPEED_MS)
      this.recent.shift();
  }

  /** The first entry only marks where the time starts. */
  private speed(): number {
    const [first, ...rest] = this.recent;
    if (!first || !rest.length) return 0;
    const px = rest.reduce((sum, e) => sum + e.px, 0);
    return px / Math.max(8, (rest[rest.length - 1]?.time ?? 0) - first.time);
  }

  private flickedAgain(time: number): boolean {
    const speed = this.speed();
    const [from] = this.recent;
    if (this.recent.length < 3 && !(from && this.last - from.time >= NOTCH_MS)) return false;
    if (speed >= this.fastest) {
      this.fastest = speed;
      this.slowest = speed;
      return false;
    }
    if (time - this.turnedAt >= REARM_MS && speed >= FAST && speed >= this.slowest * FASTER)
      return true;
    this.slowest = Math.min(this.slowest, speed);
    return false;
  }
}

const LINE_PX = 16;

/** A wheel event's vertical movement in pixels, whatever unit it is reported in. */
export function wheelPixels(e: Pick<WheelEvent, "deltaMode" | "deltaY">, height: number): number {
  if (e.deltaMode === 1) return e.deltaY * LINE_PX;
  if (e.deltaMode === 2) return e.deltaY * height;
  return e.deltaY;
}

/** Zooming, also by a pinch on a trackpad, moving around a zoomed page, or a browser shortcut. */
function zooming(e: WheelEvent): boolean {
  return e.ctrlKey || e.metaKey || e.altKey || (window.visualViewport?.scale ?? 1) > 1.01;
}

type Turn = (direction: "next" | "prev", time: number) => void;

// One judge for the whole app, fed on every screen: the inertia of the flick that opened
// the next volume, or that scrolled a list before the reader opened, turns no page.
const judge = new WheelJudge();
let reader: { current: Turn } | undefined;

export function handleWheel(e: WheelEvent): void {
  if (Math.abs(e.deltaX) > Math.abs(e.deltaY)) {
    judge.skip(e.timeStamp);
    return;
  }
  const px = wheelPixels(e, window.innerHeight);
  const stage = e.target instanceof Element && e.target.closest(".stage");
  if (!reader || !stage || zooming(e)) {
    judge.ignore(e.timeStamp, px);
    return;
  }
  const direction = judge.feed(e.timeStamp, px);
  if (direction) reader.current(direction, e.timeStamp);
}

// Passive: nothing is prevented, so the browser's zoom and scrolling are as usual.
if (typeof window !== "undefined")
  window.addEventListener("wheel", handleWheel, { passive: true, capture: true });

/** Turns pages by the wheel over .stage. Returns the function that stops it. */
export function registerWheel(turn: { current: Turn }): () => void {
  reader = turn;
  return () => {
    if (reader === turn) reader = undefined;
  };
}

export function useWheel(turn: Turn, enabled: boolean): void {
  const ref = useRef(turn);
  ref.current = turn;
  useLayoutEffect(() => (enabled ? registerWheel(ref) : undefined), [enabled]);
}
