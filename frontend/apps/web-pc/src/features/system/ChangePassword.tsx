import { App, Form, Input, Modal } from 'antd';
import { useMutation } from '@tanstack/react-query';
import { api } from '../../api/client';
import { t } from '../../i18n';

export function ChangePassword({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { message } = App.useApp();
  const [form] = Form.useForm();
  const m = useMutation({
    mutationFn: (b: object) => api.post('/api/v1/auth/password', b),
    onSuccess: () => { message.success(t('密码已修改，下次登录生效')); onClose(); },
    onError: (e: Error) => { message.error(e.message); },
  });
  return (
    <Modal title={t('修改密码')} open={open} onCancel={onClose} confirmLoading={m.isPending} destroyOnClose width={420}
      onOk={async () => { const v = await form.validateFields().catch(() => null); if (!v) return; m.mutate({ old_password: v.old, new_password: v.pw }); }}>
      <Form form={form} layout="vertical" preserve={false}>
        <Form.Item name="old" label={t('原密码')} rules={[{ required: true }]}><Input.Password autoComplete="current-password" /></Form.Item>
        <Form.Item name="pw" label={t('新密码')} rules={[{ required: true }, { min: 8, message: t('至少 8 位') }]}><Input.Password autoComplete="new-password" /></Form.Item>
        <Form.Item name="pw2" label={t('确认新密码')} dependencies={['pw']} rules={[{ required: true }, ({ getFieldValue }) => ({
          validator: (_, v) => (v === getFieldValue('pw') ? Promise.resolve() : Promise.reject(new Error(t('两次输入不一致')))) })]}>
          <Input.Password autoComplete="new-password" /></Form.Item>
      </Form>
    </Modal>
  );
}
