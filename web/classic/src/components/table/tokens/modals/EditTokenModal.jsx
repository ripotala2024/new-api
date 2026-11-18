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

import React, { useEffect, useState, useContext, useRef } from 'react';
import {
  API,
  showError,
  showSuccess,
  timestamp2string,
  renderGroupOption,
  getCurrencyConfig,
  getModelCategories,
  selectFilter,
  isAdmin,
} from '../../../../helpers';
import {
  quotaToDisplayAmount,
  displayAmountToQuota,
} from '../../../../helpers/quota';
import { useIsMobile } from '../../../../hooks/common/useIsMobile';
import {
  Button,
  SideSheet,
  Space,
  Spin,
  Typography,
  Card,
  Tag,
  Avatar,
  Form,
  Col,
  Row,
  InputNumber,
} from '@douyinfe/semi-ui';
import {
  IconCreditCard,
  IconLink,
  IconSave,
  IconClose,
  IconKey,
  IconShield,
} from '@douyinfe/semi-icons';
import { useTranslation } from 'react-i18next';
import { StatusContext } from '../../../../context/Status';

const { Text, Title } = Typography;

const EditTokenModal = (props) => {
  const { t } = useTranslation();
  const [statusState, statusDispatch] = useContext(StatusContext);
  const [loading, setLoading] = useState(false);
  const isMobile = useIsMobile();
  const formApiRef = useRef(null);
  const [models, setModels] = useState([]);
  const [groups, setGroups] = useState([]);
  const [tokenGroups, setTokenGroups] = useState([]);
  const [showQuotaInput, setShowQuotaInput] = useState(false);
  const isEdit = props.editingToken.id !== undefined;
  const isAdminUser = isAdmin();
  const adminView = !!props.adminView && isAdminUser;
  const [channels, setChannels] = useState([]);
  const [channelSearching, setChannelSearching] = useState(false);
  const [channelRouteOn, setChannelRouteOn] = useState(false);
  const channelSearchTimerRef = useRef(null);
  // 多分组配置由 AvailableGroupsModal 负责编辑，本弹窗不展示这两个字段，
  // 但必须原样透传：后端 UpdateToken 是无条件覆盖，缺字段会被写成零值。
  const passthroughRef = useRef({ groups: '', smart_route_enabled: false });

  const getInitValues = () => ({
    name: '',
    remain_quota: 0,
    remain_amount: 0,
    expired_time: -1,
    unlimited_quota: true,
    model_limits_enabled: false,
    model_limits: [],
    allow_ips: '',
    trace_disabled: false,
    group: '',
    dept_id: 0,
    cross_group_retry: false,
    remark: '',
    tokenCount: 1,
    rpm_limit: 0,
    channel_route_enabled: false,
    channel_route_id: 0,
  });

  const handleCancel = () => {
    props.handleClose();
  };

  const setExpiredTime = (month, day, hour, minute) => {
    let now = new Date();
    let timestamp = now.getTime() / 1000;
    let seconds = month * 30 * 24 * 60 * 60;
    seconds += day * 24 * 60 * 60;
    seconds += hour * 60 * 60;
    seconds += minute * 60;
    if (!formApiRef.current) return;
    if (seconds !== 0) {
      timestamp += seconds;
      formApiRef.current.setValue('expired_time', timestamp2string(timestamp));
    } else {
      formApiRef.current.setValue('expired_time', -1);
    }
  };

  const loadChannels = async (keyword = '') => {
    if (!isAdminUser) return;
    setChannelSearching(true);
    try {
      const url = keyword
        ? `/api/channel/search?keyword=${encodeURIComponent(keyword)}&p=1&page_size=100`
        : `/api/channel/?p=1&page_size=100`;
      const res = await API.get(url);
      const { success, data } = res.data;
      if (success) {
        const items = data?.items || [];
        const sortFn = (a, b) => {
          const aEnabled = a.status === 1 ? 0 : 1;
          const bEnabled = b.status === 1 ? 0 : 1;
          if (aEnabled !== bEnabled) return aEnabled - bEnabled;
          return (a.id || 0) - (b.id || 0);
        };
        const sorted = [...items].sort(sortFn);
        if (keyword) {
          // 搜索时替换列表，但保留当前已选中的渠道（避免选中项消失）
          const selectedId = Number(
            formApiRef.current?.getValue('channel_route_id') || 0,
          );
          setChannels((prev) => {
            const map = new Map();
            for (const c of sorted) map.set(c.id, c);
            if (selectedId && !map.has(selectedId)) {
              const existing = prev.find((c) => c.id === selectedId);
              if (existing) map.set(selectedId, existing);
            }
            return Array.from(map.values()).sort(sortFn);
          });
        } else {
          setChannels((prev) => {
            const map = new Map();
            for (const c of sorted) map.set(c.id, c);
            // 初始加载时保留已通过 ensureChannelOption 加入的选中渠道
            for (const c of prev) {
              if (!map.has(c.id)) map.set(c.id, c);
            }
            return Array.from(map.values()).sort(sortFn);
          });
        }
      }
    } catch (_) {
      // ignore
    } finally {
      setChannelSearching(false);
    }
  };

  const handleChannelSearch = (value) => {
    if (channelSearchTimerRef.current) {
      clearTimeout(channelSearchTimerRef.current);
    }
    channelSearchTimerRef.current = setTimeout(() => {
      loadChannels(value);
    }, 300);
  };

  const ensureChannelOption = async (id) => {
    if (!isAdminUser || !id) return;
    if (channels.some((c) => c.id === id)) return;
    try {
      const res = await API.get(`/api/channel/${id}`);
      const { success, data } = res.data;
      if (success && data) {
        setChannels((prev) => {
          if (prev.some((c) => c.id === data.id)) return prev;
          return [...prev, data].sort((a, b) => {
            const aEnabled = a.status === 1 ? 0 : 1;
            const bEnabled = b.status === 1 ? 0 : 1;
            if (aEnabled !== bEnabled) return aEnabled - bEnabled;
            return (a.id || 0) - (b.id || 0);
          });
        });
      }
    } catch (_) {
      // ignore
    }
  };

  const loadModels = async () => {
    let res = await API.get(`/api/user/models`);
    const { success, message, data } = res.data;
    if (success) {
      const categories = getModelCategories(t);
      let localModelOptions = data.map((model) => {
        let icon = null;
        for (const [key, category] of Object.entries(categories)) {
          if (key !== 'all' && category.filter({ model_name: model })) {
            icon = category.icon;
            break;
          }
        }
        return {
          label: (
            <span className='flex items-center gap-1'>
              {icon}
              {model}
            </span>
          ),
          value: model,
        };
      });
      setModels(localModelOptions);
    } else {
      showError(t(message));
    }
  };

  const loadGroups = async () => {
    // 管理员视图按令牌所有者取可用分组，与后端 UpdateTokenAdmin 的
    // validateTokenGroups(令牌所有者 group/tag) 校验口径保持一致
    const ownerId = props.editingToken?.user_id;
    const groupsUrl =
      adminView && ownerId
        ? `/api/user/${ownerId}/groups`
        : `/api/user/self/groups`;
    let res = await API.get(groupsUrl);
    const { success, message, data, order } = res.data;
    if (success) {
      let localGroupOptions = Object.entries(data).map(([group, info]) => ({
        label: info.desc,
        value: group,
        ratio: info.ratio,
        displayName: info.display_name || '',
      }));
      // Sort by backend-provided order (JSON config order)
      if (order && Array.isArray(order)) {
        const orderMap = new Map(order.map((key, idx) => [key, idx]));
        localGroupOptions.sort((a, b) => {
          const ia = orderMap.has(a.value) ? orderMap.get(a.value) : Infinity;
          const ib = orderMap.has(b.value) ? orderMap.get(b.value) : Infinity;
          return ia - ib;
        });
      }
      if (statusState?.status?.default_use_auto_group) {
        if (localGroupOptions.some((group) => group.value === 'auto')) {
          localGroupOptions.sort((a, b) => (a.value === 'auto' ? -1 : 1));
        }
      }
      setGroups(localGroupOptions);
      // if (statusState?.status?.default_use_auto_group && formApiRef.current) {
      //   formApiRef.current.setValue('group', 'auto');
      // }
    } else {
      showError(t(message));
    }
  };

  const loadTokenGroups = async () => {
    try {
      const res = await API.get('/api/token-dept/', {
        params: { p: 1, page_size: 100 },
      });
      const { success, data } = res.data;
      if (success) {
        const fetched = (data.items || data.data || [])
          .filter((g) => g.status === 1)
          .map((g) => ({
            label: g.name,
            value: g.id,
          }));
        // 合并：保留 ensureDeptOption 可能已补入、但不在本次返回中的部门项，
        // 避免 adminView 下他人部门被覆盖导致回显成 ID。
        setTokenGroups((prev) => {
          const fetchedIds = new Set(fetched.map((g) => g.value));
          const extras = prev.filter((g) => !fetchedIds.has(g.value));
          return [...fetched, ...extras];
        });
      }
    } catch (_) {}
  };

  // adminView 下编辑他人令牌时，其部门可能不属于当前管理员，
  // 不在 loadTokenGroups 返回的选项中，需补入以便回显部门名称而非 ID。
  const ensureDeptOption = (deptId, deptName) => {
    if (!deptId || deptId <= 0) return;
    setTokenGroups((prev) => {
      if (prev.some((g) => g.value === deptId)) return prev;
      return [...prev, { label: deptName || `#${deptId}`, value: deptId }];
    });
  };

  const loadToken = async () => {
    setLoading(true);
    let data;
    if (adminView) {
      // 管理员视图：后端无单条跨用户 GET，直接用列表行数据回填
      data = { ...props.editingToken };
    } else {
      let res = await API.get(`/api/token/${props.editingToken.id}`);
      const { success, message, data: resData } = res.data;
      if (!success) {
        showError(message);
        setLoading(false);
        return;
      }
      data = resData;
    }
    passthroughRef.current = {
      groups: data.groups ?? '',
      smart_route_enabled: Boolean(data.smart_route_enabled),
    };
    if (data.expired_time !== -1) {
      data.expired_time = timestamp2string(data.expired_time);
    }
    if (data.model_limits !== '' && data.model_limits != null) {
      data.model_limits =
        typeof data.model_limits === 'string'
          ? data.model_limits.split(',')
          : data.model_limits;
    } else {
      data.model_limits = [];
    }
    data.remain_amount = Number(
      quotaToDisplayAmount(data.remain_quota || 0).toFixed(6),
    );
    // Admin policy normalization
    data.rpm_limit = Number(data.rpm_limit || 0);
    data.channel_route_id = Number(data.channel_route_id || 0);
    data.channel_route_enabled =
      Boolean(data.channel_route_enabled) || data.channel_route_id > 0;
    data.trace_disabled = Boolean(data.trace_disabled);
    if (formApiRef.current) {
      formApiRef.current.setValues({ ...getInitValues(), ...data });
    }
    setChannelRouteOn(!!data.channel_route_enabled);
    if (isAdminUser && data.channel_route_id > 0) {
      ensureChannelOption(data.channel_route_id);
    }
    if (data.dept_id > 0) {
      ensureDeptOption(data.dept_id, data.dept_name);
    }
    setLoading(false);
  };

  useEffect(() => {
    if (formApiRef.current) {
      if (!isEdit) {
        formApiRef.current.setValues(getInitValues());
      }
    }
    loadModels();
    loadGroups();
    // owner 变化必须重取可用分组：不同用户的分组集合不同
  }, [props.editingToken.id, props.editingToken.user_id, adminView]);

  useEffect(() => {
    if (props.visiable) {
      // 每次打开弹窗都刷新部门下拉，避免其他用户新增/改名部门后
      // 本会话下拉仍是旧列表（原先仅在切换令牌 id 时加载，需重新登录才更新）。
      loadTokenGroups();
      if (isEdit) {
        loadToken();
      } else {
        formApiRef.current?.setValues(getInitValues());
        setChannelRouteOn(false);
        passthroughRef.current = { groups: '', smart_route_enabled: false };
      }
      if (isAdminUser && channels.length === 0) {
        loadChannels('');
      }
    } else {
      formApiRef.current?.reset();
      setChannelRouteOn(false);
    }
  }, [props.visiable, props.editingToken.id]);

  const generateRandomSuffix = () => {
    const characters =
      'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789';
    let result = '';
    for (let i = 0; i < 6; i++) {
      result += characters.charAt(
        Math.floor(Math.random() * characters.length),
      );
    }
    return result;
  };

  const submit = async (values) => {
    setLoading(true);
    if (isEdit) {
      let { tokenCount: _tc, remain_quota: _rq, remain_amount: _ra, ...localInputs } = values;
      // 编辑态不提交余额：余额是并发热字段，表单里的值是打开弹窗那一刻的旧快照，
      // 整值提交会抹掉填写期间发生的扣费。改余额请走「调整」入口（增量语义）。
      // 后端同样忽略编辑接口里的 remain_quota，此处删除只是不发无效字段。
      if (localInputs.expired_time !== -1) {
        let time = Date.parse(localInputs.expired_time);
        if (isNaN(time)) {
          showError(t('过期时间格式错误！'));
          setLoading(false);
          return;
        }
        localInputs.expired_time = Math.ceil(time / 1000);
      }
      localInputs.model_limits = localInputs.model_limits.join(',');
      localInputs.model_limits_enabled = localInputs.model_limits.length > 0;
      // Admin policy fields: only send when current user is admin; clear channel id when disabled
      if (!isAdminUser) {
        delete localInputs.rpm_limit;
        delete localInputs.channel_route_enabled;
        delete localInputs.channel_route_id;
      } else {
        localInputs.rpm_limit = Math.max(0, parseInt(localInputs.rpm_limit, 10) || 0);
        if (!localInputs.channel_route_enabled) {
          localInputs.channel_route_id = 0;
        } else if (!localInputs.channel_route_id) {
          showError(t('请选择要绑定的渠道'));
          setLoading(false);
          return;
        }
      }
      let res = await API.put(adminView ? `/api/token/all` : `/api/token/`, {
        ...localInputs,
        ...passthroughRef.current,
        id: parseInt(props.editingToken.id),
      });
      const { success, message } = res.data;
      if (success) {
        showSuccess(t('令牌更新成功！'));
        props.refresh();
        props.handleClose();
      } else {
        showError(t(message));
      }
    } else {
      const count = parseInt(values.tokenCount, 10) || 1;
      let successCount = 0;
      for (let i = 0; i < count; i++) {
        let { tokenCount: _tc, ...localInputs } = values;
        const baseName =
          values.name.trim() === '' ? 'default' : values.name.trim();
        if (i !== 0 || values.name.trim() === '') {
          localInputs.name = `${baseName}-${generateRandomSuffix()}`;
        } else {
          localInputs.name = baseName;
        }
        localInputs.remain_quota = localInputs.unlimited_quota
          ? 0
          : displayAmountToQuota(localInputs.remain_amount);
        if (!localInputs.unlimited_quota && localInputs.remain_quota <= 0) {
          showError(t('请输入金额'));
          setLoading(false);
          break;
        }

        if (localInputs.expired_time !== -1) {
          let time = Date.parse(localInputs.expired_time);
          if (isNaN(time)) {
            showError(t('过期时间格式错误！'));
            setLoading(false);
            break;
          }
          localInputs.expired_time = Math.ceil(time / 1000);
        }
        localInputs.model_limits = localInputs.model_limits.join(',');
        localInputs.model_limits_enabled = localInputs.model_limits.length > 0;
        if (!isAdminUser) {
          delete localInputs.rpm_limit;
          delete localInputs.channel_route_enabled;
          delete localInputs.channel_route_id;
        } else {
          localInputs.rpm_limit = Math.max(0, parseInt(localInputs.rpm_limit, 10) || 0);
          if (!localInputs.channel_route_enabled) {
            localInputs.channel_route_id = 0;
          } else if (!localInputs.channel_route_id) {
            showError(t('请选择要绑定的渠道'));
            setLoading(false);
            break;
          }
        }
        let res = await API.post(`/api/token/`, localInputs);
        const { success, message } = res.data;
        if (success) {
          successCount++;
        } else {
          showError(t(message));
          break;
        }
      }
      if (successCount > 0) {
        showSuccess(t('令牌创建成功，请在列表页面点击复制获取令牌！'));
        props.refresh();
        props.handleClose();
      }
    }
    setLoading(false);
  };

  return (
    <SideSheet
      placement={isEdit ? 'right' : 'left'}
      title={
        <Space>
          {isEdit ? (
            <Tag color='blue' shape='circle'>
              {t('更新')}
            </Tag>
          ) : (
            <Tag color='green' shape='circle'>
              {t('新建')}
            </Tag>
          )}
          <Title heading={4} className='m-0'>
            {isEdit ? t('更新令牌信息') : t('创建新的令牌')}
          </Title>
        </Space>
      }
      bodyStyle={{ padding: '0' }}
      visible={props.visiable}
      width={isMobile ? '100%' : 600}
      footer={
        <div className='flex justify-end bg-white'>
          <Space>
            <Button
              theme='solid'
              className='!rounded-lg'
              onClick={() => formApiRef.current?.submitForm()}
              icon={<IconSave />}
              loading={loading}
            >
              {t('提交')}
            </Button>
            <Button
              theme='light'
              className='!rounded-lg'
              type='primary'
              onClick={handleCancel}
              icon={<IconClose />}
            >
              {t('取消')}
            </Button>
          </Space>
        </div>
      }
      closeIcon={null}
      onCancel={() => handleCancel()}
    >
      <Spin spinning={loading}>
        <Form
          key={isEdit ? 'edit' : 'new'}
          initValues={getInitValues()}
          getFormApi={(api) => (formApiRef.current = api)}
          onSubmit={submit}
        >
          {({ values }) => (
            <div className='p-2'>
              {/* 基本信息 */}
              <Card className='!rounded-2xl shadow-sm border-0'>
                <div className='flex items-center mb-2'>
                  <Avatar size='small' color='blue' className='mr-2 shadow-md'>
                    <IconKey size={16} />
                  </Avatar>
                  <div>
                    <Text className='text-lg font-medium'>{t('基本信息')}</Text>
                    <div className='text-xs text-gray-600'>
                      {t('设置令牌的基本信息')}
                    </div>
                  </div>
                </div>
                <Row gutter={12}>
                  <Col span={24}>
                    <Form.Input
                      field='name'
                      label={t('名称')}
                      placeholder={t('请输入名称')}
                      rules={[{ required: true, message: t('请输入名称') }]}
                      showClear
                    />
                  </Col>
                  <Col span={24}>
                    <Form.TextArea
                      field='remark'
                      label={t('备注')}
                      placeholder={t('请输入备注信息')}
                      autosize
                      rows={1}
                      maxCount={200}
                      showClear
                    />
                  </Col>
                  {/* 因为可以用令牌多分组进行分配，所以不需要令牌分组了 */}
                  <Col span={24} style={{ display: 'none' }}>
                    {groups.length > 0 ? (
                      <Form.Select
                        field='group'
                        label={t('令牌分组')}
                        placeholder={t('令牌分组，默认为用户的分组')}
                        optionList={groups}
                        renderOptionItem={renderGroupOption}
                        filter={(input, option) => {
                          const q = input.toLowerCase();
                          return (
                            option.value?.toLowerCase().includes(q) ||
                            (typeof option.label === 'string' &&
                              option.label.toLowerCase().includes(q))
                          );
                        }}
                        showClear
                        style={{ width: '100%' }}
                      />
                    ) : (
                      <Form.Select
                        placeholder={t('管理员未设置用户可选分组')}
                        disabled
                        label={t('令牌分组')}
                        style={{ width: '100%' }}
                      />
                    )}
                  </Col>
                  <Col span={24}>
                    <Form.Select
                      field='dept_id'
                      label={t('所属部门')}
                      placeholder={t('无部门')}
                      optionList={[
                        { label: t('无部门'), value: 0 },
                        ...tokenGroups,
                      ]}
                      showClear
                      style={{ width: '100%' }}
                    />
                    {values.dept_id > 0 && (
                      <div className='text-xs text-orange-500 mt-1'>
                        {t('由部门控制')}
                      </div>
                    )}
                  </Col>
                  <Col
                    span={24}
                    style={{
                      display: values.group === 'auto' ? 'block' : 'none',
                    }}
                  >
                    <Form.Switch
                      field='cross_group_retry'
                      label={t('跨分组重试')}
                      size='default'
                      extraText={t(
                        '开启后，当前分组渠道失败时会按顺序尝试下一个分组的渠道',
                      )}
                    />
                  </Col>
                  <Col xs={24} sm={24} md={24} lg={10} xl={10}>
                    <Form.DatePicker
                      field='expired_time'
                      label={t('过期时间')}
                      type='dateTime'
                      placeholder={t('请选择过期时间')}
                      rules={[
                        { required: true, message: t('请选择过期时间') },
                        {
                          validator: (rule, value) => {
                            // 允许 -1 表示永不过期，也允许空值在必填校验时被拦截
                            if (value === -1 || !value)
                              return Promise.resolve();
                            const time = Date.parse(value);
                            if (isNaN(time)) {
                              return Promise.reject(t('过期时间格式错误！'));
                            }
                            if (time <= Date.now()) {
                              return Promise.reject(
                                t('过期时间不能早于当前时间！'),
                              );
                            }
                            return Promise.resolve();
                          },
                        },
                      ]}
                      showClear
                      style={{ width: '100%' }}
                    />
                  </Col>
                  <Col xs={24} sm={24} md={24} lg={14} xl={14}>
                    <Form.Slot label={t('过期时间快捷设置')}>
                      <Space wrap>
                        <Button
                          theme='light'
                          type='primary'
                          onClick={() => setExpiredTime(0, 0, 0, 0)}
                        >
                          {t('永不过期')}
                        </Button>
                        <Button
                          theme='light'
                          type='tertiary'
                          onClick={() => setExpiredTime(1, 0, 0, 0)}
                        >
                          {t('一个月')}
                        </Button>
                        <Button
                          theme='light'
                          type='tertiary'
                          onClick={() => setExpiredTime(0, 1, 0, 0)}
                        >
                          {t('一天')}
                        </Button>
                        <Button
                          theme='light'
                          type='tertiary'
                          onClick={() => setExpiredTime(0, 0, 1, 0)}
                        >
                          {t('一小时')}
                        </Button>
                      </Space>
                    </Form.Slot>
                  </Col>
                  {!isEdit && (
                    <Col span={24}>
                      <Form.InputNumber
                        field='tokenCount'
                        label={t('新建数量')}
                        min={1}
                        extraText={t('批量创建时会在名称后自动添加随机后缀')}
                        rules={[
                          { required: true, message: t('请输入新建数量') },
                        ]}
                        style={{ width: '100%' }}
                      />
                    </Col>
                  )}
                </Row>
              </Card>

              {/* 额度设置 */}
              <Card className='!rounded-2xl shadow-sm border-0'>
                <div className='flex items-center mb-2'>
                  <Avatar size='small' color='green' className='mr-2 shadow-md'>
                    <IconCreditCard size={16} />
                  </Avatar>
                  <div>
                    <Text className='text-lg font-medium'>{t('额度设置')}</Text>
                    <div className='text-xs text-gray-600'>
                      {t('设置令牌可用额度和数量')}
                    </div>
                  </div>
                </div>
                <Row gutter={12}>
                  <Col span={24}>
                    <Form.InputNumber
                      field='remain_amount'
                      label={t('金额')}
                      prefix={getCurrencyConfig().symbol}
                      placeholder={t('输入金额')}
                      precision={6}
                      // 编辑态只读：余额是并发热字段，表单值为打开弹窗那一刻的旧
                      // 快照，整值提交会抹掉填写期间的扣费。改余额请用「调整余额」。
                      disabled={isEdit || values.unlimited_quota}
                      min={0}
                      step={0.000001}
                      onChange={(val) => {
                        const amount = val === '' || val == null ? 0 : val;
                        formApiRef.current?.setValue('remain_amount', amount);
                        formApiRef.current?.setValue(
                          'remain_quota',
                          displayAmountToQuota(amount),
                        );
                      }}
                      style={{ width: '100%' }}
                      showClear={!isEdit}
                      extraText={
                        isEdit
                          ? t('余额不在此处修改，请使用「调整余额」以免覆盖并发扣费')
                          : undefined
                      }
                    />
                  </Col>
                  <Col span={24}>
                    <div
                      className='text-xs cursor-pointer mt-1'
                      style={{ color: 'var(--semi-color-text-2)' }}
                      onClick={() => setShowQuotaInput((v) => !v)}
                    >
                      {showQuotaInput
                        ? `▾ ${t('收起原生额度输入')}`
                        : `▸ ${t('使用原生额度输入')}`}
                    </div>
                    <div style={{ display: showQuotaInput ? 'block' : 'none' }} className='mt-2'>
                      <Form.InputNumber
                        field='remain_quota'
                        label={t('额度')}
                        placeholder={t('输入额度')}
                        disabled={isEdit || values.unlimited_quota}
                        min={0}
                        step={500000}
                        rules={
                          isEdit || values.unlimited_quota
                            ? []
                            : [{ required: true, message: t('请输入额度') }]
                        }
                        onChange={(val) => {
                          const quota = val === '' || val == null ? 0 : val;
                          formApiRef.current?.setValue('remain_quota', quota);
                          formApiRef.current?.setValue(
                            'remain_amount',
                            Number(quotaToDisplayAmount(quota).toFixed(6)),
                          );
                        }}
                        style={{ width: '100%' }}
                        showClear
                      />
                    </div>
                  </Col>
                  <Col span={24}>
                    <Form.Switch
                      field='unlimited_quota'
                      label={t('无限额度')}
                      size='default'
                      extraText={t(
                        '令牌的额度仅用于限制令牌本身的最大额度使用量，实际的使用受到账户的剩余额度限制',
                      )}
                    />
                  </Col>
                </Row>
              </Card>

              {/* 访问限制 */}
              <Card className='!rounded-2xl shadow-sm border-0'>
                <div className='flex items-center mb-2'>
                  <Avatar
                    size='small'
                    color='purple'
                    className='mr-2 shadow-md'
                  >
                    <IconLink size={16} />
                  </Avatar>
                  <div>
                    <Text className='text-lg font-medium'>{t('访问限制')}</Text>
                    <div className='text-xs text-gray-600'>
                      {t('设置令牌的访问限制')}
                    </div>
                  </div>
                </div>
                <Row gutter={12}>
                  <Col span={24}>
                    <Form.Select
                      field='model_limits'
                      label={t('模型限制列表')}
                      placeholder={t(
                        '请选择该令牌支持的模型，留空支持所有模型',
                      )}
                      multiple
                      optionList={models}
                      extraText={t('非必要，不建议启用模型限制')}
                      filter={selectFilter}
                      autoClearSearchValue={false}
                      searchPosition='dropdown'
                      showClear
                      style={{ width: '100%' }}
                    />
                  </Col>
                  <Col span={24}>
                    <Form.TextArea
                      field='allow_ips'
                      label={t('IP白名单（支持CIDR表达式）')}
                      placeholder={t('允许的IP，一行一个，不填写则不限制')}
                      autosize
                      rows={1}
                      extraText={t(
                        '请勿过度信任此功能，IP可能被伪造，请配合nginx和cdn等网关使用',
                      )}
                      showClear
                      style={{ width: '100%' }}
                    />
                  </Col>
                  <Col span={24}>
                    <Form.Switch
                      field='trace_disabled'
                      label={t('关闭会话轨迹')}
                      extraText={t(
                        '关闭后仅影响未来采集，历史会话轨迹仍保留；仍需开启全局和用户级轨迹开关',
                      )}
                    />
                  </Col>
                </Row>
              </Card>

              {isAdminUser && (
                <Card className='!rounded-2xl shadow-sm border-0'>
                  <div className='flex items-center mb-2'>
                    <Avatar
                      size='small'
                      color='orange'
                      className='mr-2 shadow-md'
                    >
                      <IconShield size={16} />
                    </Avatar>
                    <div>
                      <Text className='text-lg font-medium'>
                        {t('管理员策略')}
                      </Text>
                      <div className='text-xs text-gray-600'>
                        {t('仅管理员可见：该密钥的速率限制与渠道绑定')}
                      </div>
                    </div>
                  </div>
                  <Row gutter={12}>
                    <Col span={24}>
                      <Form.InputNumber
                        field='rpm_limit'
                        label={t('RPM 限制（每个密钥）')}
                        placeholder={t('0 表示不限速')}
                        min={0}
                        step={1}
                        precision={0}
                        extraText={t(
                          '0 表示不限速。仅统计 60 秒滑动窗口内的成功请求。',
                        )}
                        style={{ width: '100%' }}
                      />
                    </Col>
                    <Col span={24}>
                      <Form.Switch
                        field='channel_route_enabled'
                        label={t('绑定到指定渠道')}
                        extraText={t(
                          '启用后，该密钥仅路由到所选渠道，并跳过负载均衡。',
                        )}
                        onChange={(checked) => {
                          setChannelRouteOn(!!checked);
                          if (!checked) {
                            formApiRef.current?.setValue('channel_route_id', 0);
                          }
                        }}
                      />
                    </Col>
                    <Col span={24}>
                      <Form.Select
                        field='channel_route_id'
                        label={t('绑定渠道')}
                        placeholder={t('按 ID 或名称搜索...')}
                        optionList={channels.map((c) => ({
                          value: c.id,
                          label: `#${c.id} ${c.name}`,
                          channel: c,
                        }))}
                        filter
                        remote
                        loading={channelSearching}
                        onSearch={handleChannelSearch}
                        autoClearSearchValue={false}
                        searchPosition='dropdown'
                        showClear
                        emptyContent={t('未找到渠道。')}
                        extraText={t(
                          '启用绑定时必填。已禁用的渠道仍可被命中。',
                        )}
                        dropdownStyle={{ maxHeight: 360, overflowY: 'auto' }}
                        renderSelectedItem={(option) => {
                          const c = option?.channel;
                          if (!c) return option?.label || '';
                          return (
                            <span className='inline-flex items-center gap-2'>
                              <span>#{c.id} {c.name}</span>
                              <Tag
                                size='small'
                                color={c.status === 1 ? 'green' : 'red'}
                                shape='circle'
                              >
                                {c.status === 1 ? t('已启用') : t('已禁用')}
                              </Tag>
                            </span>
                          );
                        }}
                        renderOptionItem={(renderProps) => {
                          const {
                            disabled,
                            selected,
                            focused,
                            className,
                            style,
                            onMouseEnter,
                            onClick,
                            channel: c,
                            label,
                          } = renderProps;
                          const optionClassName = [
                            'flex items-center gap-3 px-3 py-2 transition-all duration-150 rounded-lg mx-2 my-1',
                            focused && 'bg-blue-50',
                            selected && 'bg-blue-100 text-blue-700',
                            disabled && 'opacity-50 cursor-not-allowed',
                            !disabled && 'hover:bg-gray-50 cursor-pointer',
                            className,
                          ]
                            .filter(Boolean)
                            .join(' ');
                          return (
                            <div
                              style={style}
                              className={optionClassName}
                              onClick={() => !disabled && onClick && onClick()}
                              onMouseEnter={() =>
                                onMouseEnter && onMouseEnter()
                              }
                            >
                              <div className='flex-1 min-w-0'>
                                <div className='text-sm font-medium truncate'>
                                  {c ? `#${c.id} ${c.name}` : label}
                                </div>
                                {c?.tag ? (
                                  <div className='text-xs text-gray-500 truncate'>
                                    {c.tag}
                                  </div>
                                ) : null}
                              </div>
                              {c ? (
                                <Tag
                                  size='small'
                                  color={c.status === 1 ? 'green' : 'red'}
                                  shape='circle'
                                  className='flex-shrink-0'
                                >
                                  {c.status === 1
                                    ? t('已启用')
                                    : t('已禁用')}
                                </Tag>
                              ) : null}
                            </div>
                          );
                        }}
                        style={{ width: '100%' }}
                        disabled={!channelRouteOn}
                      />
                    </Col>
                  </Row>
                </Card>
              )}
            </div>
          )}
        </Form>
      </Spin>
    </SideSheet>
  );
};

export default EditTokenModal;
