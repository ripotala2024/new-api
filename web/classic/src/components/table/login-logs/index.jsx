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
import { Layout } from '@douyinfe/semi-ui';
import CardPro from '../../common/ui/CardPro';
import LoginLogsTable from './LoginLogsTable';
import LoginLogsActions from './LoginLogsActions';
import LoginLogsFilters from './LoginLogsFilters';
import ColumnSelectorModal from './modals/ColumnSelectorModal';
import ContentModal from './modals/ContentModal';
import { useLoginLogsData } from '../../../hooks/login-logs/useLoginLogsData';
import { useIsMobile } from '../../../hooks/common/useIsMobile';
import { createCardProPagination } from '../../../helpers/utils';

const LoginLogsPage = () => {
  const loginLogsData = useLoginLogsData();
  const isMobile = useIsMobile();

  return (
    <>
      {/* Modals */}
      <ColumnSelectorModal {...loginLogsData} />
      <ContentModal {...loginLogsData} />

      <Layout>
        <CardPro
          type='type2'
          statsArea={<LoginLogsActions {...loginLogsData} />}
          searchArea={<LoginLogsFilters {...loginLogsData} />}
          paginationArea={createCardProPagination({
            currentPage: loginLogsData.activePage,
            pageSize: loginLogsData.pageSize,
            total: loginLogsData.logCount,
            onPageChange: loginLogsData.handlePageChange,
            onPageSizeChange: loginLogsData.handlePageSizeChange,
            isMobile: isMobile,
            t: loginLogsData.t,
          })}
          t={loginLogsData.t}
        >
          <LoginLogsTable {...loginLogsData} />
        </CardPro>
      </Layout>
    </>
  );
};

export default LoginLogsPage;
