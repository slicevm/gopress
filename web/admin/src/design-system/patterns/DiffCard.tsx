import { Check, ShieldAlert, X } from 'lucide-react';
import type { PendingApproval } from '../../api/types';
import { Badge } from '../primitives/Badge';
import { Button } from '../primitives/Button';

export function DiffCard({
  approval,
  resolved,
  busy,
  onDecision,
}: {
  approval: PendingApproval;
  resolved?: 'approved' | 'rejected';
  busy?: boolean;
  onDecision: (id: string, decision: 'approve' | 'reject') => void;
}) {
  return (
    <div
      style={{
        border: '1px solid var(--gp-primary)',
        background: 'var(--gp-surface-subtle)',
        borderRadius: 10,
        padding: 12,
        marginTop: 8,
      }}
    >
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontWeight: 700, fontSize: 12.5 }}>
          <ShieldAlert size={14} color="var(--gp-primary)" />
          {approval.title}
        </span>
        <Badge tone={resolved === 'approved' ? 'success' : resolved === 'rejected' ? 'danger' : 'warning'}>
          {resolved ? resolved.toUpperCase() : 'HITL APPROVAL'}
        </Badge>
      </div>

      <p style={{ margin: '6px 0 8px', fontSize: 12, color: 'var(--gp-text-secondary)' }}>
        {approval.description}
      </p>

      {(approval.before !== undefined || approval.after !== undefined) && (
        <div
          className="gp-mono"
          style={{
            fontSize: 11,
            background: 'var(--gp-surface)',
            border: '1px solid var(--gp-border)',
            borderRadius: 7,
            padding: 8,
            marginBottom: 10,
            overflowX: 'auto',
          }}
        >
          {approval.before !== undefined && (
            <div style={{ color: 'var(--gp-danger-text)' }}>
              - {typeof approval.before === 'string' ? approval.before : JSON.stringify(approval.before)}
            </div>
          )}
          {approval.after !== undefined && (
            <div style={{ color: 'var(--gp-success-text)' }}>
              + {typeof approval.after === 'string' ? approval.after : JSON.stringify(approval.after)}
            </div>
          )}
        </div>
      )}

      {!resolved && (
        <div style={{ display: 'flex', gap: 8 }}>
          <Button
            size="sm"
            variant="primary"
            disabled={busy}
            icon={<Check size={13} />}
            onClick={() => onDecision(approval.id, 'approve')}
          >
            Approve & Apply
          </Button>
          <Button
            size="sm"
            variant="secondary"
            disabled={busy}
            icon={<X size={13} />}
            onClick={() => onDecision(approval.id, 'reject')}
          >
            Reject
          </Button>
        </div>
      )}
    </div>
  );
}
