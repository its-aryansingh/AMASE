interface Scheduled {
  at: number
  run: () => Promise<void>
}

export class ScenarioClock {
  private time = Date.parse('2026-11-29T10:00:00Z')
  private queue: Scheduled[] = []

  get now() { return this.time }

  after(delay: number, run: Scheduled['run']) {
    const job = { at: this.time + delay, run }
    const index = this.queue.findIndex((next) => next.at > job.at)
    if (index === -1) this.queue.push(job)
    else this.queue.splice(index, 0, job)
  }

  async advanceBy(ms: number) {
    const target = this.time + ms
    for (let job = this.queue[0]; job && job.at <= target; job = this.queue[0]) {
      this.queue.shift()
      this.time = job.at
      await job.run()
    }
    this.time = target
  }
}
