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
import type { TFunction } from 'i18next'
import * as z from 'zod'
import { useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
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
import { Switch } from '@/components/ui/switch'

const createGroupRequestLimitDialogSchema = (t: TFunction) => z.object({
  groupName: z.string().trim().min(1, t('Group name is required')),
  enabled: z.boolean(),
  concurrency: z.number().min(1, t('Concurrency must be at least 1')),
  requestsPerMinute: z
    .number()
    .min(0, t('Requests per minute cannot be less than 0')),
  queueWaitMs: z.number().min(0, t('Queue wait time cannot be less than 0')),
})

type GroupRequestLimitDialogFormValues = z.infer<
  ReturnType<typeof createGroupRequestLimitDialogSchema>
>

export type GroupRequestLimitEntryData = {
  groupName: string
  enabled: boolean
  concurrency: number
  requestsPerMinute: number
  queueWaitMs: number
}

type GroupRequestLimitDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  onSave: (data: GroupRequestLimitEntryData) => void
  groups?: string[]
  editData?: GroupRequestLimitEntryData | null
}

export function GroupRequestLimitDialog({
  open,
  onOpenChange,
  onSave,
  groups = [],
  editData,
}: GroupRequestLimitDialogProps) {
  const { t } = useTranslation()
  const isEditMode = !!editData
  const groupRequestLimitDialogSchema = useMemo(
    () => createGroupRequestLimitDialogSchema(t),
    [t]
  )

  const form = useForm<GroupRequestLimitDialogFormValues>({
    resolver: zodResolver(groupRequestLimitDialogSchema),
    defaultValues: {
      groupName: '',
      enabled: true,
      concurrency: 2,
      requestsPerMinute: 10,
      queueWaitMs: 30000,
    },
  })

  useEffect(() => {
    form.reset(
      editData || {
        groupName: '',
        enabled: true,
        concurrency: 2,
        requestsPerMinute: 10,
        queueWaitMs: 30000,
      }
    )
  }, [editData, form, open])

  const handleSubmit = (values: GroupRequestLimitDialogFormValues) => {
    onSave({
      ...values,
      groupName: values.groupName.trim(),
    })
    form.reset()
    onOpenChange(false)
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='sm:max-w-[520px]'>
        <DialogHeader>
          <DialogTitle>
            {isEditMode ? t('Edit group usage limit') : t('Add group usage limit')}
          </DialogTitle>
          <DialogDescription>
            {t('Only this group is limited. Other groups are not affected.')}
          </DialogDescription>
        </DialogHeader>

        <Form {...form}>
          <form
            onSubmit={form.handleSubmit(handleSubmit)}
            className='space-y-4'
          >
            <FormField
              control={form.control}
              name='groupName'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Group to limit')}</FormLabel>
                  <FormControl>
                    <Combobox
                      options={groups.map((group) => ({
                        value: group,
                        label: group,
                      }))}
                      value={field.value}
                      onValueChange={(value) => field.onChange(value || '')}
                      placeholder={t('For example, slow_group')}
                      searchPlaceholder={t('Select or type group name')}
                      emptyText={t('No existing groups found')}
                      allowCustomValue
                      className='w-full'
                      disabled={isEditMode}
                    />
                  </FormControl>
                  <FormDescription>
                    {isEditMode
                      ? t('The group name cannot be changed while editing. Delete and add a new rule to rename it.')
                      : t('After this is filled, only this group is limited.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='enabled'
              render={({ field }) => (
                <FormItem className='flex flex-row items-center justify-between rounded-lg border p-4'>
                  <div className='space-y-0.5'>
                    <FormLabel>{t('Enable this group limit')}</FormLabel>
                    <FormDescription>
                      {t('When disabled, this rule is saved but temporarily inactive.')}
                    </FormDescription>
                  </div>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </FormItem>
              )}
            />

            <div className='grid gap-4 md:grid-cols-3'>
              <FormField
                control={form.control}
                name='concurrency'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Maximum concurrent requests')}</FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={1}
                        step={1}
                        {...field}
                        onChange={(e) =>
                          field.onChange(parseInt(e.target.value) || 1)
                        }
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='requestsPerMinute'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Maximum requests per minute')}</FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={0}
                        step={1}
                        {...field}
                        onChange={(e) =>
                          field.onChange(parseInt(e.target.value) || 0)
                        }
                      />
                    </FormControl>
                    <FormDescription>{t('0 means unlimited')}</FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='queueWaitMs'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Maximum queue wait')}</FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={0}
                        step={1}
                        value={Math.round(field.value / 1000)}
                        onChange={(e) =>
                          field.onChange((parseInt(e.target.value) || 0) * 1000)
                        }
                      />
                    </FormControl>
                    <FormDescription>
                      {t('Unit: seconds. 0 uses the default 30 seconds')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </div>

            <DialogFooter>
              <Button
                type='button'
                variant='outline'
                onClick={() => onOpenChange(false)}
              >
                {t('Cancel')}
              </Button>
              <Button type='submit'>
                {isEditMode ? t('Update') : t('Add')}
              </Button>
            </DialogFooter>
          </form>
        </Form>
      </DialogContent>
    </Dialog>
  )
}
