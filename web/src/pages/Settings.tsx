import { useState } from 'react';
import {
  Alert,
  Button,
  Descriptions,
  Divider,
  Form,
  Input,
  InputNumber,
  Select,
  Typography,
  message,
} from 'antd';
import { changePassword, putStatsCapture } from '../api/client';
import { translate as t } from '../i18n';
import type { ConfigResponse } from '../api/types';
import { useIsMobile } from '../components/useIsMobile';

export function SettingsPage({
  config,
  onLogout,
  onConfigSaved,
}: {
  config: ConfigResponse;
  onLogout: () => void;
  onConfigSaved?: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [form] = Form.useForm();
  const isMobile = useIsMobile();
  const [captureForm] = Form.useForm();
  const [captureBusy, setCaptureBusy] = useState(false);
  const captureMode = Form.useWatch('mode', captureForm) as string | undefined;

  const submit = async (v: { oldPassword: string; newPassword: string }) => {
    setBusy(true);
    try {
      await changePassword(v.oldPassword, v.newPassword);
      message.success(t('密码已更新，请重新登录'));
      onLogout();
    } catch (err) {
      message.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const submitCapture = async (v: {
    mode: string;
    sampleRate?: number;
    maxBytes: number;
    retain: string;
    headerNames?: string[];
  }) => {
    setCaptureBusy(true);
    try {
      const headerNames = [
        ...new Set((v.headerNames ?? []).map((name) => name.trim().toLowerCase()).filter(Boolean)),
      ];
      await putStatsCapture({
        mode: v.mode,
        sampleRate: v.sampleRate ?? 0.01,
        maxBytes: v.maxBytes,
        retain: v.retain,
        headerNames,
      });
      captureForm.setFieldValue('headerNames', headerNames);
      message.success(t('捕获配置已保存'));
      onConfigSaved?.();
    } catch (err) {
      message.error(err instanceof Error ? err.message : String(err));
    } finally {
      setCaptureBusy(false);
    }
  };

  return (
    <div style={{ padding: isMobile ? 12 : 20, width: '100%', maxWidth: 760, margin: '0 auto', overflowX: 'hidden' }}>
      <Typography.Title level={4} style={{ marginTop: 0 }}>
        {t('设置')}
      </Typography.Title>

      <Descriptions size="small" column={1} bordered>
        <Descriptions.Item label={t('数据面监听')}>{config.gateway.listen}</Descriptions.Item>
        <Descriptions.Item label={t('管理端监听')}>{config.admin.listen}</Descriptions.Item>
        <Descriptions.Item label={t('stats 路径')}>{config.stats?.path || '—'}</Descriptions.Item>
        <Descriptions.Item label={t('明细保留')}>{config.stats?.retainRequests || t('默认 168h')}</Descriptions.Item>
        <Descriptions.Item label={t('聚合保留')}>{config.stats?.retainRollups || t('默认 2160h')}</Descriptions.Item>
      </Descriptions>

      <Divider orientation="left">{t('捕获')}</Divider>
      <Form
        form={captureForm}
        layout="vertical"
        style={{ maxWidth: 360 }}
        initialValues={{
          mode: config.stats?.capture?.mode ?? 'off',
          sampleRate: config.stats?.capture?.sampleRate ?? 0.01,
          maxBytes: config.stats?.capture?.maxBytes ?? 1048576,
          retain: config.stats?.capture?.retain ?? '24h',
          headerNames: config.stats?.capture?.headerNames ?? [],
        }}
        onFinish={submitCapture}
      >
        <Form.Item name="mode" label={t('捕获模式')}>
          <Select
            options={[
              { value: 'off', label: t('不捕获'), desc: t('不保存任何请求头或正文') },
              { value: 'header', label: t('仅请求头'), desc: t('每个请求都保存请求头，不保存正文') },
              { value: 'errors', label: t('仅错误'), desc: t('失败请求保存请求头和正文，成功只保存请求头') },
              { value: 'sample', label: t('抽样'), desc: t('被抽中的请求保存请求头和正文，其余只保存请求头') },
            ]}
            optionRender={(option) => (
              <div>
                <div>{option.label}</div>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {option.data.desc as string}
                </Typography.Text>
              </div>
            )}
          />
        </Form.Item>
        <Form.Item
          name="headerNames"
          label={t('请求头名称')}
          extra={t('留空保存全部请求头；填写后只保存列出的请求头')}
          hidden={captureMode === 'off'}
        >
          <Select mode="tags" tokenSeparators={[',', ' ']} placeholder="x-custom, accept" />
        </Form.Item>
        <Form.Item name="sampleRate" label={t('抽样比例')} hidden={captureMode !== 'sample'}>
          <InputNumber min={0} max={1} step={0.01} style={{ width: '100%' }} />
        </Form.Item>
        <Form.Item name="maxBytes" label={t('预览上限（字节）')}>
          <InputNumber min={1024} max={1048576} step={1024} style={{ width: '100%' }} />
        </Form.Item>
        <Form.Item name="retain" label={t('保留时长')}>
          <Input placeholder="24h" />
        </Form.Item>
        <Button type="primary" htmlType="submit" loading={captureBusy}>
          {t('保存')}
        </Button>
      </Form>

      <Divider orientation="left">{t('修改密码')}</Divider>
      <Alert type="info" showIcon message={t('修改成功后当前会话会失效，需要用新密码重新登录。')} style={{ marginBottom: 12 }} />
      <Form form={form} layout="vertical" style={{ maxWidth: 360 }} onFinish={submit}>
        <Form.Item name="oldPassword" label={t('当前密码')} rules={[{ required: true }]}>
          <Input.Password />
        </Form.Item>
        <Form.Item name="newPassword" label={t('新密码（至少 8 位）')} rules={[{ required: true, min: 8 }]}>
          <Input.Password />
        </Form.Item>
        <Button type="primary" htmlType="submit" loading={busy}>
          {t('保存')}
        </Button>
      </Form>
    </div>
  );
}
