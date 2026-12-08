export function RichText({ text }: { text: string }) {
  return (
    <div>
      {text.split(/(\*\*[^*]+\*\*|`[^`]+`)/g).map((part, idx) => {
        if (part.startsWith('**') && part.endsWith('**')) {
          return <strong key={idx}>{part.slice(2, -2)}</strong>;
        }
        if (part.startsWith('`') && part.endsWith('`')) {
          return (
            <code
              key={idx}
              className="gp-mono"
              style={{
                fontSize: 11.5,
                padding: '1px 4px',
                borderRadius: 4,
                background: 'rgba(148,163,184,0.18)',
              }}
            >
              {part.slice(1, -1)}
            </code>
          );
        }
        return <span key={idx}>{part}</span>;
      })}
    </div>
  );
}
