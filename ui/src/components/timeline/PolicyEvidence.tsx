import { cn } from '../../lib/cn.ts'
import type { PolicyDecidedData } from '../../api/types.ts'
import { decimal } from '../shell/format.ts'

export function PolicyEvidence({ decisions }: { decisions: readonly PolicyDecidedData[] }) {
  if (decisions.length === 0) return null

  return (
    <ol aria-label="Policy decisions" className="policy-chain">
      {decisions.map(({ source, verdict, rules, decided_in_ns, fingerprint }, index) => (
        <li key={index} className={cn('policy-evidence', index < decisions.length - 1 ? 'text-fg-3' : 'text-fg-2')}>
          {index > 0 && <span aria-hidden="true">→</span>}
          <span>{source} · <strong className="font-medium">{verdict}</strong> · {rules?.length ? rules.join(', ') : 'no rule matched'} ·
            {' decided in ' + decimal(decided_in_ns / 1000) + ' µs'}{fingerprint && <span title={fingerprint}> · fp {fingerprint.slice(0, 6)}</span>}
          </span>
        </li>
      ))}
    </ol>
  )
}
