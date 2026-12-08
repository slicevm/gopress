import { Lock } from 'lucide-react';
import { useState } from 'react';
import { api } from '../api/client';
import { Button } from '../design-system/primitives/Button';

export function ImporterVaultForm({
  jobId,
  onSessionCreated,
  onToast,
}: {
  jobId: string;
  onSessionCreated: (jobId: string, protocol: string) => void;
  onToast: (tone: 'success' | 'error', text: string) => void;
}) {
  const [showForm, setShowForm] = useState(true);
  const [proto, setProto] = useState<'sftp' | 'ftp' | 'local'>('sftp');
  const [ftpHost, setFtpHost] = useState('');
  const [ftpPort, setFtpPort] = useState('22');
  const [ftpUser, setFtpUser] = useState('');
  const [ftpPass, setFtpPass] = useState('');
  const [remotePath, setRemotePath] = useState('/var/www/html');
  const [dbHost, setDbHost] = useState('');
  const [dbName, setDbName] = useState('wordpress');
  const [dbUser, setDbUser] = useState('');
  const [dbPass, setDbPass] = useState('');

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    try {
      const res = await api.createImportSession({
        protocol: proto,
        ftp_host: ftpHost,
        ftp_port: Number(ftpPort) || (proto === 'sftp' ? 22 : 21),
        ftp_user: ftpUser,
        ftp_pass: ftpPass,
        remote_wp_path: remotePath,
        db_host: dbHost,
        db_port: 3306,
        db_user: dbUser,
        db_pass: dbPass,
        db_name: dbName,
      });
      setShowForm(false);
      setFtpPass('');
      setDbPass('');
      onSessionCreated(res.job_id, res.protocol);
    } catch (err) {
      onToast('error', (err as Error).message);
    }
  }

  return (
    <div style={{ padding: 12, borderBottom: '1px solid var(--gp-border)', background: 'var(--gp-surface-subtle)' }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 8 }}>
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 12, fontWeight: 700 }}>
          <Lock size={12} color="var(--gp-success)" />
          {jobId ? `Vault Session: ${jobId}` : 'Connect Source WordPress Site'}
        </span>
        <button
          onClick={() => setShowForm((v) => !v)}
          style={{
            border: 'none',
            background: 'transparent',
            color: 'var(--gp-primary)',
            fontSize: 11.5,
            fontWeight: 600,
            cursor: 'pointer',
          }}
        >
          {showForm ? 'Hide' : 'Configure'}
        </button>
      </div>

      {showForm && (
        <form onSubmit={handleSubmit} style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 6 }}>
            <select
              className="gp-select"
              style={{ padding: '6px 8px', fontSize: 12 }}
              value={proto}
              onChange={(e) => {
                const v = e.target.value as 'sftp' | 'ftp' | 'local';
                setProto(v);
                setFtpPort(v === 'sftp' ? '22' : '21');
                if (v === 'local') setRemotePath('reference/wordpress');
              }}
            >
              <option value="sftp">SFTP (SSH)</option>
              <option value="ftp">FTP</option>
              <option value="local">Local WP Path</option>
            </select>
            <input
              className="gp-input"
              style={{ padding: '6px 8px', fontSize: 12 }}
              placeholder={proto === 'local' ? 'reference/wordpress' : '/var/www/html'}
              value={remotePath}
              onChange={(e) => setRemotePath(e.target.value)}
            />
          </div>

          {proto !== 'local' && (
            <>
              <div style={{ display: 'grid', gridTemplateColumns: '2fr 1fr', gap: 6 }}>
                <input
                  className="gp-input"
                  style={{ padding: '6px 8px', fontSize: 12 }}
                  placeholder="FTP/SFTP Host"
                  value={ftpHost}
                  onChange={(e) => setFtpHost(e.target.value)}
                />
                <input
                  className="gp-input"
                  style={{ padding: '6px 8px', fontSize: 12 }}
                  placeholder="Port"
                  value={ftpPort}
                  onChange={(e) => setFtpPort(e.target.value)}
                />
              </div>
              <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 6 }}>
                <input
                  className="gp-input"
                  style={{ padding: '6px 8px', fontSize: 12 }}
                  placeholder="FTP User"
                  value={ftpUser}
                  onChange={(e) => setFtpUser(e.target.value)}
                />
                <input
                  className="gp-input"
                  type="password"
                  style={{ padding: '6px 8px', fontSize: 12 }}
                  placeholder="FTP Password"
                  value={ftpPass}
                  onChange={(e) => setFtpPass(e.target.value)}
                />
              </div>
            </>
          )}

          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 6 }}>
            <input
              className="gp-input"
              style={{ padding: '6px 8px', fontSize: 12 }}
              placeholder="MySQL Host (optional)"
              value={dbHost}
              onChange={(e) => setDbHost(e.target.value)}
            />
            <input
              className="gp-input"
              style={{ padding: '6px 8px', fontSize: 12 }}
              placeholder="DB Name"
              value={dbName}
              onChange={(e) => setDbName(e.target.value)}
            />
          </div>
          {dbHost && (
            <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 6 }}>
              <input
                className="gp-input"
                style={{ padding: '6px 8px', fontSize: 12 }}
                placeholder="DB User"
                value={dbUser}
                onChange={(e) => setDbUser(e.target.value)}
              />
              <input
                className="gp-input"
                type="password"
                style={{ padding: '6px 8px', fontSize: 12 }}
                placeholder="DB Password"
                value={dbPass}
                onChange={(e) => setDbPass(e.target.value)}
              />
            </div>
          )}

          <Button size="sm" variant="primary" type="submit" icon={<Lock size={12} />}>
            Vault Credentials & Start Session
          </Button>
        </form>
      )}
    </div>
  );
}
