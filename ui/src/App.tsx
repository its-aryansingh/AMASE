import { useState } from 'react'
import { mockTasks, mockTimeline } from './api/mock'
import type { Harness, Task } from './api/types'

const stateColors = {
  working: 'bg-blue-500/15 text-blue-300 border-blue-500/20',
  approval: 'bg-amber-500/15 text-amber-300 border-amber-500/20',
  green: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/20',
  signal: 'bg-violet-500/15 text-violet-300 border-violet-500/20',
}

const harnessColors: Record<Harness, string> = {
  claude: 'border-orange-400/40 bg-orange-400/10 text-orange-300',
  codex: 'border-sky-400/40 bg-sky-400/10 text-sky-300',
  acp: 'border-fuchsia-400/40 bg-fuchsia-400/10 text-fuchsia-300',
}

function HarnessBadge({ harness }: { harness: Harness }) {
  return (
    <span className={`rounded-md border px-1.5 py-0.5 text-[10px] font-semibold uppercase ${harnessColors[harness]}`}>
      {harness}
    </span>
  )
}

function Sidebar({ tasks, selected, onSelect }: { tasks: Task[]; selected: string; onSelect: (id: string) => void }) {
  const [showNew, setShowNew] = useState(false)

  return (
    <aside className="flex w-64 shrink-0 flex-col border-r border-white/[0.07] bg-[#0d1016]">
      <div className="flex h-14 items-center justify-between border-b border-white/[0.07] px-4">
        <div className="flex items-center gap-2">
          <div className="grid size-7 place-items-center rounded-lg bg-gradient-to-br from-indigo-400 to-violet-600 text-xs font-bold text-white">A</div>
          <span className="text-sm font-semibold tracking-tight">AMASE</span>
        </div>
        <button type="button" onClick={() => setShowNew(true)} className="grid size-7 place-items-center rounded-md border border-white/10 text-lg text-slate-300 hover:bg-white/5" aria-label="New task">+</button>
      </div>

      {showNew && (
        <div className="m-3 rounded-lg border border-indigo-400/20 bg-indigo-400/[0.06] p-3">
          <label className="mb-2 block text-[11px] font-medium uppercase tracking-wider text-slate-400">New task</label>
          <input className="mb-2 w-full rounded-md border border-white/10 bg-[#11151d] px-2.5 py-2 text-xs outline-none focus:border-indigo-400/50" placeholder="Repository" />
          <select className="mb-2 w-full rounded-md border border-white/10 bg-[#11151d] px-2.5 py-2 text-xs outline-none" defaultValue="claude">
            <option value="claude">Claude</option>
            <option value="codex">Codex</option>
            <option value="acp">ACP</option>
          </select>
          <div className="flex gap-2">
            <button type="button" onClick={() => setShowNew(false)} className="flex-1 rounded-md border border-white/10 px-2 py-1.5 text-xs text-slate-300">Cancel</button>
            <button type="button" onClick={() => setShowNew(false)} className="flex-1 rounded-md bg-indigo-500 px-2 py-1.5 text-xs font-semibold text-white">Create</button>
          </div>
        </div>
      )}

      <div className="px-3 py-3 text-[10px] font-semibold uppercase tracking-[0.16em] text-slate-500">Worktrees</div>
      <div className="space-y-1 px-2">
        {tasks.map((task) => (
          <button
            type="button"
            key={task.id}
            onClick={() => onSelect(task.id)}
            className={`w-full rounded-lg border px-3 py-2.5 text-left transition ${selected === task.id ? 'border-white/10 bg-white/[0.07]' : 'border-transparent hover:bg-white/[0.03]'}`}
          >
            <div className="mb-1.5 flex items-center justify-between gap-2">
              <HarnessBadge harness={task.harness} />
              <span className={`rounded-full border px-1.5 py-0.5 text-[9px] uppercase ${stateColors[task.state]}`}>{task.state === 'approval' ? 'needs approval' : task.state}</span>
            </div>
            <div className="truncate text-xs font-medium text-slate-200">{task.title}</div>
            <div className="mt-1 truncate font-mono text-[10px] text-slate-500">{task.branch}</div>
          </button>
        ))}
      </div>
    </aside>
  )
}

function ToolCard({ item }: { item: typeof mockTimeline[number] }) {
  if (!item.tool) return null
  const tool = item.tool
  return (
    <div className="rounded-lg border border-white/[0.08] bg-[#10141b]">
      <div className="flex items-center justify-between border-b border-white/[0.06] px-3 py-2">
        <div className="flex items-center gap-2">
          <span className="rounded bg-slate-700/60 px-1.5 py-0.5 font-mono text-[10px] text-slate-300">{tool.tool}</span>
          <span className="font-mono text-xs text-slate-400">{tool.path}</span>
        </div>
        <span className={`rounded-full border px-2 py-0.5 text-[10px] ${tool.verdict === 'allow' ? 'border-emerald-400/20 bg-emerald-400/10 text-emerald-300' : 'border-rose-400/20 bg-rose-400/10 text-rose-300'}`}>
          {tool.verdict}
        </span>
      </div>
      <div className="flex items-center gap-2 px-3 py-2 text-[10px] text-slate-500">
        <span>CAVA {tool.category}</span>
        {tool.ruleIds.map((rule) => <span key={rule} className="rounded border border-white/[0.07] px-1.5 py-0.5">{rule}</span>)}
      </div>
    </div>
  )
}

function Timeline() {
  const [denied, setDenied] = useState(false)
  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <div className="flex h-14 items-center justify-between border-b border-white/[0.07] px-5">
        <div>
          <div className="text-sm font-semibold">Add retry backoff</div>
          <div className="mt-0.5 font-mono text-[10px] text-slate-500">task-claude · turn 2</div>
        </div>
        <div className="flex items-center gap-2">
          <button type="button" className="rounded-md border border-white/10 px-3 py-1.5 text-xs text-slate-300 hover:bg-white/5">Interrupt</button>
          <button type="button" className="rounded-md border border-rose-400/20 px-3 py-1.5 text-xs text-rose-300 hover:bg-rose-400/10">Stop</button>
        </div>
      </div>

      <div className="flex-1 overflow-y-auto px-5 py-5">
        <div className="mx-auto max-w-3xl space-y-4">
          {mockTimeline.map((item) => (
            <div key={item.id}>
              {item.kind === 'text' && (
                <div className="flex gap-3">
                  <div className="mt-1 size-6 shrink-0 rounded-md bg-indigo-500/20 text-center text-xs leading-6 text-indigo-300">A</div>
                  <div className="pt-0.5 text-sm leading-6 text-slate-300">{item.text}</div>
                </div>
              )}
              {item.kind === 'tool' && <ToolCard item={item} />}
              {item.kind === 'marker' && (
                <div className="flex items-center gap-2 rounded-md border border-violet-400/15 bg-violet-400/[0.06] px-3 py-2 text-[11px] text-violet-300">
                  <span className="font-semibold uppercase">Pin</span><span className="text-violet-300/70">{item.text}</span>
                </div>
              )}
              {item.kind === 'approval' && (
                <div className="rounded-lg border border-amber-400/25 bg-amber-400/[0.07] p-4">
                  <div className="mb-3 flex items-center gap-2 text-xs font-semibold text-amber-300">
                    <span className="size-2 rounded-full bg-amber-400"></span>
                    Approval required
                  </div>
                  <div className="mb-4 text-sm text-slate-300">{item.text}</div>
                  {denied ? (
                    <div className="flex gap-2">
                      <input className="min-w-0 flex-1 rounded-md border border-white/10 bg-[#0d1016] px-3 py-2 text-xs outline-none" placeholder="Reason for denial" />
                      <button type="button" onClick={() => setDenied(false)} className="rounded-md border border-white/10 px-3 py-2 text-xs text-slate-300">Cancel</button>
                    </div>
                  ) : (
                    <div className="flex gap-2">
                      <button type="button" className="rounded-md bg-emerald-500 px-3 py-2 text-xs font-semibold text-white">Approve</button>
                      <button type="button" onClick={() => setDenied(true)} className="rounded-md border border-rose-400/20 px-3 py-2 text-xs text-rose-300">Deny</button>
                    </div>
                  )}
                </div>
              )}
            </div>
          ))}
        </div>
      </div>
    </main>
  )
}

function RightPane() {
  return (
    <aside className="flex w-[23rem] shrink-0 flex-col border-l border-white/[0.07] bg-[#0d1016]">
      <div className="flex h-14 items-center justify-between border-b border-white/[0.07] px-4">
        <span className="text-xs font-semibold text-slate-300">Turn diff</span>
        <button type="button" className="rounded-md border border-white/10 px-2.5 py-1.5 text-[10px] text-slate-400">Rewind</button>
      </div>
      <div className="border-b border-white/[0.07] px-4 py-3">
        <div className="mb-2 flex items-center justify-between text-[10px] text-slate-500">
          <span>internal/client/retry.go</span><span>+12 -4</span>
        </div>
        <pre className="overflow-hidden text-[11px] leading-5"><code>
          <span className="block text-slate-600">  for attempt := range maxAttempts {'{'}</span>
          <span className="block bg-rose-500/10 text-rose-300">-   time.Sleep(time.Second)</span>
          <span className="block bg-emerald-500/10 text-emerald-300">+   time.Sleep(backoff(attempt))</span>
          <span className="block text-slate-600">    if err := call(); err == nil {'{'}</span>
          <span className="block text-slate-600">      return nil</span>
        </code></pre>
      </div>
      <div className="grid grid-cols-2 gap-px border-b border-white/[0.07] bg-white/[0.07]">
        <div className="bg-[#0d1016] px-4 py-3"><div className="text-[10px] text-slate-500">Cache hit</div><div className="mt-1 text-sm font-semibold">82.4%</div></div>
        <div className="bg-[#0d1016] px-4 py-3"><div className="text-[10px] text-slate-500">Tokens</div><div className="mt-1 text-sm font-semibold">18.6k</div></div>
        <div className="bg-[#0d1016] px-4 py-3"><div className="text-[10px] text-slate-500">Shadow price</div><div className="mt-1 text-sm font-semibold text-slate-400">Unavailable</div></div>
        <div className="bg-[#0d1016] px-4 py-3"><div className="text-[10px] text-slate-500">Ledger</div><div className="mt-1 text-sm font-semibold text-emerald-300">Verified</div></div>
      </div>
    </aside>
  )
}

export default function App() {
  const [selected, setSelected] = useState(mockTasks[0].id)

  return (
    <div className="flex h-screen overflow-hidden bg-[#090b10] text-slate-100">
      <Sidebar tasks={mockTasks} selected={selected} onSelect={setSelected} />
      <Timeline />
      <RightPane />
    </div>
  )
}
