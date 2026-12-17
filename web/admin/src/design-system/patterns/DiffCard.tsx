import { Check, CheckCircle2, RotateCcw, ShieldAlert, X, XCircle } from 'lucide-react';
import type { PendingApproval } from '../../api/types';
import { Badge } from '../primitives/Badge';
import { Button } from '../primitives/Button';

interface VerificationInfo {
  kind?: string;
  target?: string;
  passed?: boolean;
  summary?: string;
}

export function DiffCard({
  approval,
  resolved,
  busy,
  onDecision,
  onRollback,
}: {
  approval: PendingApproval;
  resolved?: 'approved' | 'rejected';
  busy?: boolean;
  onDecision: (id: string, decision: 'approve' | 'reject') => void;
  onRollback?: () => void;
}) {
  const isStagePromote = approval.tool === 'stage_promote';
  const afterObj = (approval.after && typeof approval.after === 'object' ? approval.after : null) as {
    diff?: string;
    verification?: VerificationInfo;
  } | null;
  const beforeObj = (approval.before && typeof approval.before === 'object' ? approval.before : null) as {
    files?: string[];
    verification?: VerificationInfo;
  } | null;
  const verification = afterObj?.verification || beforeObj?.verification;
  const unifiedDiff = typeof afterObj?.diff === 'string' ? afterObj.diff : '';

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
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontWeight: 700, fontSize: 12.5 }}>
          <ShieldAlert size={14} color="var(--gp-primary)" />
          {approval.title}
        </span>
        <div style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}>
          {verification && (
            <Badge tone={verification.passed ? 'success' : 'danger'}>
              {verification.passed ? <CheckCircle2 size={10} /> : <XCircle size={10} />}{' '}
              {verification.passed ? 'SLICEVM VERIFIED' : 'TEST FAILED'}
            </Badge>
          )}
          <Badge tone={resolved === 'approved' ? 'success' : resolved === 'rejected' ? 'danger' : 'warning'}>
            {resolved ? resolved.toUpperCase() : isStagePromote ? 'ATOMIC DEPLOY' : 'HITL APPROVAL'}
          </Badge>
        </div>
      </div>

      <p style={{ margin: '6px 0 8px', fontSize: 12, color: 'var(--gp-text-secondary)' }}>
        {approval.description}
      </p>

      {isStagePromote && beforeObj?.files && beforeObj.files.length > 0 && (
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4, marginBottom: 8 }}>
          {beforeObj.files.map((f, idx) => (
            <span
              key={idx}
              className="gp-mono"
              style={{
                fontSize: 10.5,
                padding: '2px 6px',
                borderRadius: 5,
                background: 'var(--gp-surface)',
                border: '1px solid var(--gp-border)',
              }}
            >
              {f}
            </span>
          ))}
        </div>
      )}

      {unifiedDiff ? (
        <div
          className="gp-mono"
          style={{
            fontSize: 10.5,
            lineHeight: 1.45,
            background: 'var(--gp-surface)',
            border: '1px solid var(--gp-border)',
            borderRadius: 7,
            padding: 8,
            marginBottom: 10,
            maxHeight: 220,
            overflow: 'auto',
            whiteSpace: 'pre',
          }}
        >
          {unifiedDiff.split('\n').map((line, i) => {
            let color = 'var(--gp-text-secondary)';
            if (line.startsWith('+') && !line.startsWith('+++')) color = 'var(--gp-success-text)';
            else if (line.startsWith('-') && !line.startsWith('---')) color = 'var(--gp-danger-text)';
            else if (line.startsWith('@@')) color = 'var(--gp-primary)';
            return (
              <div key={i} style={{ color }}>
                {line}
              </div>
            );
          })}
        </div>
      ) : (
        (approval.before !== undefined || approval.after !== undefined) && (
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
        )
      )}

      {!resolved && (
        <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
          <Button
            size="sm"
            variant="primary"
            disabled={busy}
            icon={<Check size={13} />}
            onClick={() => onDecision(approval.id, 'approve')}
          >
            {isStagePromote ? 'Approve & Hot-Deploy' : 'Approve & Apply'}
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
          {isStagePromote && onRollback && (
            <Button
              size="sm"
              variant="secondary"
              disabled={busy}
              icon={<RotateCcw size={12} />}
              onClick={onRollback}
            >
              Rollback Staging
            </Button>
          )}
        </div>
      )}
    </div>
  );
}
