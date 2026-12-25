// Made-up wheel input for the tests: notches of a mouse wheel and flicks on a trackpad
// with their inertia. Modelled, not recorded from real devices.

export interface Sample {
  time: number;
  /** Pixels; positive is down. */
  delta: number;
}
export type Random = () => number;

/** Repeatable random numbers (mulberry32). */
export function seeded(seed: number): Random {
  let a = seed;
  return () => {
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

export function notches(count: number, every: number, size = 100, start = 0): Sample[] {
  return Array.from({ length: count }, (_, i) => ({ time: start + i * every, delta: size }));
}

/** Fingers speed up, leave the pad, and the inertia fades out. `total` is roughly the pixels. */
export function flick(random: Random, total: number, start = 0): Sample[] {
  const every = random() < 0.5 ? 8 : 16;
  const touch = 60 + random() * 80;
  const fade = 280 + random() * 90;
  const peak = total / (touch / 2 + fade);
  const out: Sample[] = [];
  for (let t = every; ; t += every) {
    const speed = t < touch ? (peak * t) / touch : peak * Math.exp((touch - t) / fade);
    const delta = Math.round(speed * every * (0.9 + random() * 0.2));
    if (t > touch && delta < 1) return out;
    if (delta) out.push({ time: start + t + random() * 2, delta });
  }
}

/** The second flick stops the inertia of the first; `rest` is how long the pad is still. */
export function flicks(random: Random, totals: number[], apart: number, rest: number): Sample[] {
  let out: Sample[] = [];
  totals.forEach((total, i) => {
    const start = i * apart;
    out = out.filter((s) => s.time < start - rest);
    out.push(...flick(random, total, start));
  });
  return out;
}

/** Handed over only every so often, all that came in between as one event. */
export function batched(random: Random, input: Sample[], every: number): Sample[] {
  const phase = random() * every;
  const out: Sample[] = [];
  for (const s of input) {
    const time = phase + Math.ceil((s.time - phase) / every) * every;
    const last = out[out.length - 1];
    if (last?.time === time) last.delta += s.delta;
    else out.push({ time, delta: s.delta });
  }
  return out;
}

/** Fingers put on the pad again and again without meaning to turn: a few pixels each time. */
export function touches(random: Random, count: number): Sample[] {
  const out: Sample[] = [];
  let time = 0;
  for (let i = 0; i < count; i++) {
    time += 150 + random() * 300;
    const events = 1 + Math.floor(random() * 5);
    for (let k = 0; k < events; k++) {
      out.push({ time, delta: 1 + Math.floor(random() * 5) });
      time += random() < 0.5 ? 8 : 16;
    }
  }
  return out;
}

/**
 * Input held back while the page or the system is busy. "merged": handed over as one large
 * event. "bunched": handed over one after the other, all at the end.
 */
export function delayed(
  random: Random,
  input: Sample[],
  how: "merged" | "bunched",
  longest = 120,
): Sample[] {
  const out: Sample[] = [];
  let until = -1;
  for (const s of input) {
    if (s.time < until) {
      const last = out[out.length - 1];
      if (how === "merged" && last?.time === until) last.delta += s.delta;
      else out.push({ time: until, delta: s.delta });
      continue;
    }
    if (random() < 0.06) {
      until = s.time + 20 + random() * (longest - 20);
      out.push({ time: until, delta: s.delta });
    } else out.push({ ...s });
  }
  return out;
}
