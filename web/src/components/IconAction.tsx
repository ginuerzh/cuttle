import { Button, Tooltip, type ButtonProps } from 'antd';
import { forwardRef, type ReactNode } from 'react';

export interface IconActionProps extends Omit<ButtonProps, 'icon' | 'aria-label' | 'children'> {
  label: string;
  icon: ReactNode;
}

/** An icon-only action button that keeps its localized string on tooltip and aria-label. */
export const IconAction = forwardRef<HTMLButtonElement | HTMLAnchorElement, IconActionProps>(
  function IconAction({ label, icon, type = 'text', shape = 'circle', ...rest }, ref) {
    const button = <Button ref={ref} {...rest} type={type} shape={shape} icon={icon} aria-label={label} />;
    // antd suppresses pointer events on a disabled button, which takes the
    // tooltip with it — the wrapper keeps a hover target alive.
    const trigger = rest.disabled ? (
      <span style={{ display: 'inline-flex' }}>{button}</span>
    ) : (
      button
    );
    return <Tooltip title={label}>{trigger}</Tooltip>;
  },
);
