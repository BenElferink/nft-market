// Concurrency cap plus minimum spacing between request starts. acquire()
// resolves with the start time it reserved.
export class Gate {
  constructor(maxInFlight, minIntervalMs = 0) {
    Object.assign(this, { maxInFlight, minIntervalMs, inFlight: 0, queue: [], lastStart: -Infinity });
  }
  async acquire() {
    if (this.inFlight >= this.maxInFlight) await new Promise((r) => this.queue.push(r));
    else this.inFlight++;
    if (this.minIntervalMs) {
      for (;;) {
        const wait = this.lastStart + this.minIntervalMs - Date.now();
        if (wait <= 0) break;
        await new Promise((r) => setTimeout(r, wait));
      }
      this.lastStart = Date.now();
      return this.lastStart;
    }
    return Date.now();
  }
  release() {
    const next = this.queue.shift();
    if (next) next();
    else this.inFlight--;
  }
}
