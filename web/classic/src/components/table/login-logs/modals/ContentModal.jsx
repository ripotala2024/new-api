/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import React from 'react';
import { Modal, Button, Typography } from '@douyinfe/semi-ui';
import { IconCopy } from '@douyinfe/semi-icons';
import { useTranslation } from 'react-i18next';

const { Text } = Typography;

const ContentModal = ({ isModalOpen, setIsModalOpen, modalContent }) => {
  const { t } = useTranslation();

  const handleCopy = () => {
    navigator.clipboard.writeText(modalContent);
  };

  return (
    <Modal
      title={t('详情')}
      visible={isModalOpen}
      onCancel={() => setIsModalOpen(false)}
      footer={
        <div className='flex justify-end gap-2'>
          <Button icon={<IconCopy />} onClick={handleCopy}>
            {t('复制')}
          </Button>
          <Button onClick={() => setIsModalOpen(false)}>{t('关闭')}</Button>
        </div>
      }
    >
      <pre
        style={{
          whiteSpace: 'pre-wrap',
          wordBreak: 'break-all',
          maxHeight: 400,
          overflowY: 'auto',
          background: 'var(--semi-color-fill-0)',
          padding: 12,
          borderRadius: 8,
        }}
      >
        <Text>{modalContent}</Text>
      </pre>
    </Modal>
  );
};

export default ContentModal;
