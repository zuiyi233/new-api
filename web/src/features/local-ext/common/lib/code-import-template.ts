/*
Copyright (C) 2023-2026 QuantumNous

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

export const CODE_IMPORT_TEMPLATES = {
  redemption: {
    fileName: 'redemption-import-template.csv',
    columns: [
      'key',
      'name',
      'quota',
      'status',
      'benefit_type',
      'concurrency_mode',
      'concurrency_value',
      'benefit_expires_at',
      'expired_time',
      'batch_no',
      'campaign_name',
      'channel',
      'source_platform',
      'external_order_no',
      'notes',
    ],
    rows: [
      {
        key: 'RDM-DEMO-001',
        name: 'Redemption code sample',
        quota: 500000,
        status: 'enabled',
        benefit_type: 'quota',
        concurrency_mode: '',
        concurrency_value: '',
        benefit_expires_at: '',
        expired_time: '2026-12-31 23:59:59',
        batch_no: 'RDM-2026-04',
        campaign_name: 'Spring campaign',
        channel: 'taobao',
        source_platform: 'Taobao',
        external_order_no: 'TB202604090001',
        notes: 'Sample data, can be deleted',
      },
    ],
  },
  registration_code: {
    fileName: 'registration-code-import-template.csv',
    columns: [
      'code',
      'name',
      'max_uses',
      'status',
      'expires_at',
      'batch_no',
      'campaign_name',
      'channel',
      'source_platform',
      'external_order_no',
      'notes',
    ],
    rows: [
      {
        code: 'REG-DEMO-001',
        name: 'Registration code sample',
        max_uses: 1,
        status: 'enabled',
        expires_at: '2026-12-31 23:59:59',
        batch_no: 'REG-2026-04',
        campaign_name: 'Auto delivery',
        channel: 'xianyu',
        source_platform: 'Xianyu',
        external_order_no: 'XY202604090001',
        notes: 'Sample data, can be deleted',
      },
    ],
  },
  subscription_code: {
    fileName: 'subscription-code-import-template.csv',
    columns: [
      'code',
      'name',
      'plan_id',
      'max_uses',
      'status',
      'expires_at',
      'batch_no',
      'campaign_name',
      'channel',
      'source_platform',
      'external_order_no',
      'notes',
    ],
    rows: [
      {
        code: 'SUB-DEMO-001',
        name: 'Monthly subscription code',
        plan_id: 1,
        max_uses: 1,
        status: 'enabled',
        expires_at: '2026-12-31 23:59:59',
        batch_no: 'SUB-2026-04',
        campaign_name: 'Taobao subscription',
        channel: 'taobao',
        source_platform: 'Taobao',
        external_order_no: 'TB202604090101',
        notes: 'Please change plan_id to actual plan ID',
      },
    ],
  },
} as const

export type CodeImportTemplateKey = keyof typeof CODE_IMPORT_TEMPLATES
