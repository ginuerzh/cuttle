import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { PlusOutlined } from '@ant-design/icons';
import { IconAction } from './IconAction';

describe('IconAction', () => {
  it('names the action on aria-label and renders no text', () => {
    const html = renderToStaticMarkup(<IconAction label="刷新" icon={<PlusOutlined />} />);
    expect(html).toContain('aria-label="刷新"');
    expect(html).not.toContain('>刷新<');
  });

  it('defaults to a circular button and allows an explicit shape', () => {
    const round = renderToStaticMarkup(<IconAction label="刷新" icon={<PlusOutlined />} />);
    expect(round).toContain('ant-btn-circle');

    const explicit = renderToStaticMarkup(<IconAction label="刷新" icon={<PlusOutlined />} shape="round" />);
    expect(explicit).toContain('ant-btn-round');
    expect(explicit).not.toContain('ant-btn-circle');
  });

  it('passes disabled, danger, and type through to the button', () => {
    const off = renderToStaticMarkup(<IconAction label="删除" icon={<PlusOutlined />} disabled />);
    expect(off).toContain('disabled');
    const danger = renderToStaticMarkup(<IconAction label="删除" icon={<PlusOutlined />} danger />);
    expect(danger).toContain('ant-btn-dangerous');
    const primary = renderToStaticMarkup(<IconAction label="添加" icon={<PlusOutlined />} type="primary" />);
    expect(primary).toContain('ant-btn-primary');
  });

  it('wraps a disabled button so its tooltip still has a hover target', () => {
    const off = renderToStaticMarkup(<IconAction label="清除" icon={<PlusOutlined />} disabled />);
    // antd suppresses pointer events on a disabled button, so the wrapper must carry the hover.
    expect(off).toMatch(/<span[^>]*><button/);
  });
});
