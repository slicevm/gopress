import type { ButtonHTMLAttributes, ReactNode } from 'react';

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: 'primary' | 'secondary' | 'ghost' | 'danger' | 'success';
  size?: 'sm' | 'md';
  icon?: ReactNode;
}

const variantStyles: Record<NonNullable<ButtonProps['variant']>, React.CSSProperties> = {
  primary: {
    background: 'var(--gp-primary)',
    color: '#ffffff',
    border: '1px solid transparent',
  },
  secondary: {
    background: 'var(--gp-surface)',
    color: 'var(--gp-text)',
    border: '1px solid var(--gp-border-strong)',
  },
  ghost: {
    background: 'transparent',
    color: 'var(--gp-text-secondary)',
    border: '1px solid transparent',
  },
  danger: {
    background: 'var(--gp-danger)',
    color: '#ffffff',
    border: '1px solid transparent',
  },
  success: {
    background: 'var(--gp-success)',
    color: '#ffffff',
    border: '1px solid transparent',
  },
};

export function Button({
  variant = 'secondary',
  size = 'md',
  icon,
  children,
  style,
  disabled,
  ...rest
}: ButtonProps) {
  return (
    <button
      {...rest}
      disabled={disabled}
      style={{
        display: 'inline-flex',
        alignItems: 'center',
        justifyContent: 'center',
        gap: 6,
        borderRadius: 'var(--gp-radius-sm)',
        fontWeight: 600,
        cursor: disabled ? 'not-allowed' : 'pointer',
        opacity: disabled ? 0.55 : 1,
        padding: size === 'sm' ? '5px 10px' : '7px 14px',
        fontSize: size === 'sm' ? 12.5 : 13.5,
        transition: 'opacity 120ms ease, transform 80ms ease',
        whiteSpace: 'nowrap',
        ...variantStyles[variant],
        ...style,
      }}
    >
      {icon}
      {children}
    </button>
  );
}
