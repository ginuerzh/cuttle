// @vitest-environment jsdom
import { createRoot } from 'react-dom/client';
import { act } from 'react';
import { Popconfirm } from 'antd';
import { DeleteOutlined } from '@ant-design/icons';
import { afterEach, describe, expect, it } from 'vitest';
import { IconAction } from './IconAction';

afterEach(() => {
  document.body.innerHTML = '';
});

describe('IconAction inside Popconfirm', () => {
  it('opens the confirmation popover when the icon trigger is clicked', async () => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const root = createRoot(container);

    await act(async () => {
      root.render(
        <Popconfirm title="删除 demo?">
          <IconAction label="删除" icon={<DeleteOutlined />} size="small" danger />
        </Popconfirm>,
      );
    });

    const trigger = container.querySelector<HTMLButtonElement>('button[aria-label="删除"]');
    expect(trigger).not.toBeNull();
    expect(trigger?.textContent).toBe('');

    await act(async () => {
      trigger?.click();
    });

    expect(document.body.textContent).toContain('删除 demo?');
    await act(async () => {
      root.unmount();
    });
  });
});
