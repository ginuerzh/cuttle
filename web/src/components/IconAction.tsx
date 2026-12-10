import { Button, Tooltip, type ButtonProps } from 'antd';
import { forwardRef, type ReactNode } from 'react';

export interface IconActionProps extends Omit<ButtonProps, 'icon' | 'aria-label' | 'children'> {
  label: string;
  icon: ReactNode;
}

/** An icon-only action button that keeps its localized string on tooltip and aria-label. */
export const IconAction = forwardRef<HTMLButtonElement | HTMLAnchorElement, IconActionProps>(
  function IconAction({ label, icon, type = 'text', ...rest }, ref) {
    return (
      <Tooltip title={label}>
        <Button ref={ref} {...rest} type={type} icon={icon} aria-label={label} />
      </Tooltip>
    );
  },
);
