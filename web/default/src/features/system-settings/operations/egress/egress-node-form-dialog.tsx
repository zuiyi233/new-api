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
import { useEffect, useMemo } from 'react'
import { type Resolver, useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { useTranslation } from 'react-i18next'
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from '@/components/ui/accordion'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Separator } from '@/components/ui/separator'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { Dialog } from '@/components/dialog'
import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../../components/settings-form-layout'
import { safeNumberFieldProps } from '../../utils/numeric-field'
import { useCreateEgressNode, useUpdateEgressNode } from './hooks'
import {
  buildEgressNodeFormDefaults,
  createEgressNodeFormSchema,
  type EgressNode,
  type EgressNodeFormValues,
} from './types'

type EgressNodeFormDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  node?: EgressNode | null
}

const EGRESS_NODE_FORM_ID = 'egress-node-form'

export function EgressNodeFormDialog(props: EgressNodeFormDialogProps) {
  const { t } = useTranslation()
  const isEditing = Boolean(props.node)
  const isAutoDiscovered = props.node?.source === 'auto_discovered'
  const createMutation = useCreateEgressNode()
  const updateMutation = useUpdateEgressNode()
  const egressNodeFormSchema = useMemo(() => createEgressNodeFormSchema(t), [t])

  const form = useForm<EgressNodeFormValues>({
    resolver: zodResolver(
      egressNodeFormSchema
    ) as unknown as Resolver<EgressNodeFormValues>,
    defaultValues: buildEgressNodeFormDefaults(),
  })

  useEffect(() => {
    if (props.open) {
      form.reset(buildEgressNodeFormDefaults(props.node))
    }
  }, [form, props.node, props.open])

  const onSubmit = async (values: EgressNodeFormValues) => {
    const updateValues: Partial<EgressNodeFormValues> = { ...values }
    if (isEditing && !isAutoDiscovered && values.proxy_url.trim() === '') {
      delete updateValues.proxy_url
    }

    const res =
      isEditing && props.node
        ? await updateMutation.mutateAsync({
            id: props.node.id,
            data: updateValues,
          })
        : await createMutation.mutateAsync(values)

    if (res.success) {
      props.onOpenChange(false)
    }
  }

  const isPending = createMutation.isPending || updateMutation.isPending

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={
        isEditing
          ? isAutoDiscovered
            ? t('Configure cluster node egress')
            : t('Edit manual egress')
          : t('Add manual egress')
      }
      description={
        isAutoDiscovered
          ? t(
              'This node was discovered from the cluster. Configure its display name, line, and traffic limits here.'
            )
          : t('Manual egress is for external proxy lines outside the cluster.')
      }
      contentClassName='max-h-[85vh] overflow-y-auto sm:max-w-2xl'
      contentHeight='auto'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={isPending}
          >
            {t('Cancel')}
          </Button>
          <Button type='submit' form={EGRESS_NODE_FORM_ID} disabled={isPending}>
            {isPending ? t('Saving...') : t('Save egress node')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <SettingsForm
          id={EGRESS_NODE_FORM_ID}
          onSubmit={form.handleSubmit(onSubmit)}
          autoComplete='off'
        >
          <div className='space-y-4'>
            <h4 className='text-sm font-medium'>{t('Basic Info')}</h4>
            {isAutoDiscovered ? (
              <Alert>
                <AlertDescription>
                  {t(
                    'No need to add this node manually. Requests handled by this cluster node can go out directly through its server IP.'
                  )}
                </AlertDescription>
              </Alert>
            ) : null}
            <FormField
              control={form.control}
              name='enabled'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Enabled')}</FormLabel>
                    <FormDescription>
                      {t(
                        'Only enabled egress nodes can be selected by channels.'
                      )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />

            <div className='grid grid-cols-1 gap-4 sm:grid-cols-2'>
              {!isAutoDiscovered ? (
                <FormField
                  control={form.control}
                  name='id'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Egress node ID')}</FormLabel>
                      <FormControl>
                        <Input
                          placeholder='tokyo'
                          disabled={isEditing}
                          {...field}
                        />
                      </FormControl>
                      <FormDescription>
                        {t('Stable ID used by channel policies.')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              ) : null}

              <FormField
                control={form.control}
                name='name'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Display name')}</FormLabel>
                    <FormControl>
                      <Input placeholder={t('Tokyo egress')} {...field} />
                    </FormControl>
                    <FormDescription>
                      {t('Use a name operators can recognize.')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='region'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Region or line')}</FormLabel>
                    <FormControl>
                      <Input placeholder={t('Tokyo')} {...field} />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
              {isAutoDiscovered ? (
                <FormItem>
                  <FormLabel>{t('Cluster node')}</FormLabel>
                  <FormControl>
                    <Input
                      value={
                        props.node?.cluster_node_name || props.node?.id || ''
                      }
                      disabled
                    />
                  </FormControl>
                  <FormDescription>
                    {t('Automatically registered by NODE_NAME.')}
                  </FormDescription>
                </FormItem>
              ) : null}
            </div>
          </div>

          <Separator />

          <div className='space-y-4'>
            <h4 className='text-sm font-medium'>{t('Outbound proxy')}</h4>
            <FormField
              control={form.control}
              name='proxy_url'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Proxy address')}</FormLabel>
                  <FormControl>
                    <Input
                      type='password'
                      placeholder='socks5://user:password@127.0.0.1:1080'
                      autoComplete='new-password'
                      {...field}
                    />
                  </FormControl>
                  <FormDescription>
                    {isAutoDiscovered
                      ? t(
                          'Leave blank for cluster direct egress. Fill only when this node should use an extra proxy.'
                        )
                      : isEditing
                        ? t(
                            'Leave blank to keep the existing proxy. Enter an empty value only when creating a direct egress.'
                          )
                        : t(
                            'HTTP, HTTPS, SOCKS5, and SOCKS5H proxies are supported.'
                          )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>

          <Separator />

          <div className='space-y-4'>
            <h4 className='text-sm font-medium'>{t('Traffic limits')}</h4>
            <div className='grid grid-cols-1 gap-4 sm:grid-cols-2'>
              <FormField
                control={form.control}
                name='max_concurrency'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Concurrency limit')}</FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={0}
                        {...safeNumberFieldProps(field)}
                      />
                    </FormControl>
                    <FormDescription>{t('0 means unlimited')}</FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormField
                control={form.control}
                name='max_rps'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Per-second limit')}</FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={0}
                        {...safeNumberFieldProps(field)}
                      />
                    </FormControl>
                    <FormDescription>{t('0 means unlimited')}</FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormField
                control={form.control}
                name='max_rpm'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Per-minute limit')}</FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={0}
                        {...safeNumberFieldProps(field)}
                      />
                    </FormControl>
                    <FormDescription>{t('0 means unlimited')}</FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </div>
          </div>

          <Separator />

          <Accordion>
            <AccordionItem value='advanced'>
              <AccordionTrigger>{t('Advanced settings')}</AccordionTrigger>
              <AccordionContent className='flex flex-col gap-4 pt-2'>
                <div className='grid grid-cols-1 gap-4 sm:grid-cols-2'>
                  <FormField
                    control={form.control}
                    name='weight'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Weight')}</FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={1}
                            {...safeNumberFieldProps(field)}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <FormField
                    control={form.control}
                    name='queue_wait_ms'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Queue wait time (ms)')}</FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={0}
                            {...safeNumberFieldProps(field)}
                          />
                        </FormControl>
                        <FormDescription>
                          {t('0 means no waiting')}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <FormField
                    control={form.control}
                    name='failure_cooldown_seconds'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>
                          {t('Cooldown after failure (seconds)')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={1}
                            {...safeNumberFieldProps(field)}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </div>
                <FormField
                  control={form.control}
                  name='sticky_allowed'
                  render={({ field }) => (
                    <SettingsSwitchItem>
                      <SettingsSwitchContent>
                        <FormLabel>
                          {t('Allow conversation stickiness')}
                        </FormLabel>
                        <FormDescription>
                          {t(
                            'Allow future conversation sticky strategies to use this egress.'
                          )}
                        </FormDescription>
                      </SettingsSwitchContent>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </SettingsSwitchItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name='health_check_url'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Health check address')}</FormLabel>
                      <FormControl>
                        <Input placeholder='https://api.ipify.org' {...field} />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name='notes'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Notes')}</FormLabel>
                      <FormControl>
                        <Textarea rows={2} {...field} />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </AccordionContent>
            </AccordionItem>
          </Accordion>
        </SettingsForm>
      </Form>
    </Dialog>
  )
}
