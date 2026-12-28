/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { formatQuota } from '@/lib/format'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  getBalanceReminders,
  sendBalanceReminderSample,
  updateBalanceReminderContact,
  updateBalanceReminderSettings,
  type BalanceReminderCustomer,
  type BalanceReminderSettings,
} from './api'

const REMINDERS_KEY = ['admin-email', 'balance-reminders']
// A reply buys the customer this long before the daily emails start again.
const REPLY_PAUSE_DAYS = 3

function SettingsForm(props: { settings: BalanceReminderSettings }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const isRoot = useAuthStore((s) => s.auth.user?.role === ROLE.SUPER_ADMIN)
  const [form, setForm] = useState(props.settings)
  const save = useMutation({
    mutationFn: () => updateBalanceReminderSettings(form),
    onSuccess: () => {
      toast.success(t('Reminder settings saved'))
      queryClient.invalidateQueries({ queryKey: REMINDERS_KEY })
    },
    onError: (error: Error) => toast.error(error.message),
  })
  return (
    <div className='space-y-3 rounded-md border p-3'>
      <div className='flex items-center justify-between gap-3'>
        <Label htmlFor='reminder-enabled'>{t('Send reminders')}</Label>
        <Switch
          id='reminder-enabled'
          checked={form.enabled}
          disabled={!isRoot}
          onCheckedChange={(enabled) => setForm((f) => ({ ...f, enabled }))}
        />
      </div>
      <div className='grid gap-3 sm:grid-cols-[8rem_1fr]'>
        <div className='space-y-1.5'>
          <Label htmlFor='reminder-percent'>{t('Start at (%)')}</Label>
          <Input
            id='reminder-percent'
            type='number'
            min={1}
            max={90}
            value={form.percent}
            disabled={!isRoot}
            onChange={(e) =>
              setForm((f) => ({ ...f, percent: Number(e.target.value) }))
            }
          />
        </div>
        <div className='space-y-1.5'>
          <Label htmlFor='reminder-groups'>
            {t('Customer groups (comma-separated)')}
          </Label>
          <Input
            id='reminder-groups'
            value={form.groups}
            disabled={!isRoot}
            onChange={(e) => setForm((f) => ({ ...f, groups: e.target.value }))}
          />
        </div>
      </div>
      {isRoot && (
        <div className='flex justify-end'>
          <Button
            size='sm'
            disabled={save.isPending}
            onClick={() => save.mutate()}
          >
            {t('Save')}
          </Button>
        </div>
      )}
    </div>
  )
}

function CustomerRow(props: { customer: BalanceReminderCustomer }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const c = props.customer
  const [extra, setExtra] = useState(c.extra_emails)
  const paused = c.paused_until * 1000 > Date.now()
  const last = c.sends?.find((s) => !s.email.startsWith('operator:'))
  const save = useMutation({
    mutationFn: (pausedUntil: number) =>
      updateBalanceReminderContact(c.tenant_id, {
        extra_emails: extra,
        paused_until: pausedUntil,
      }),
    onSuccess: () => {
      toast.success(t('Saved'))
      queryClient.invalidateQueries({ queryKey: REMINDERS_KEY })
    },
    onError: (error: Error) => toast.error(error.message),
  })
  const sample = useMutation({
    mutationFn: () => sendBalanceReminderSample(c.tenant_id),
    onSuccess: (r) =>
      toast.success(t('Sample sent to {{email}}', { email: r.sent_to })),
    onError: (error: Error) => toast.error(error.message),
  })
  let status = <Badge variant='secondary'>{t('Balance OK')}</Badge>
  if (paused) {
    status = (
      <Badge variant='outline'>
        {t('Paused until {{date}}', {
          date: new Date(c.paused_until * 1000).toLocaleDateString(),
        })}
      </Badge>
    )
  } else if (c.low) {
    status = <Badge variant='destructive'>{t('Low balance')}</Badge>
  }
  return (
    <li className='space-y-2 px-3 py-3 text-sm'>
      <div className='flex flex-wrap items-center gap-2'>
        <span className='font-medium'>{c.customer}</span>
        {status}
        <span className='text-muted-foreground tabular-nums'>
          {t('{{balance}} of {{baseline}} left ({{percent}}%)', {
            balance: formatQuota(c.balance),
            baseline: formatQuota(c.baseline),
            percent: Math.round(c.percent),
          })}
        </span>
      </div>
      <p className='text-muted-foreground text-xs break-words'>
        {c.emails.length > 0
          ? t('Emails go to: {{emails}}', { emails: c.emails.join(', ') })
          : t('No email address: this customer cannot be reminded.')}
        {c.no_email.length > 0 &&
          ` ${t('Without an address: {{users}}', { users: c.no_email.join(', ') })}`}
      </p>
      {last && (
        <p className='text-muted-foreground text-xs break-words'>
          {last.error
            ? t('Last email {{day}} failed: {{error}}', {
                day: last.day,
                error: last.error,
              })
            : t('Last email: {{day}}', { day: last.day })}
        </p>
      )}
      <div className='flex flex-wrap gap-2'>
        <Input
          className='min-w-40 flex-1'
          aria-label={t('Extra addresses for {{name}}', { name: c.customer })}
          placeholder={t('Extra addresses, comma-separated')}
          value={extra}
          onChange={(e) => setExtra(e.target.value)}
        />
        <Button
          variant='outline'
          disabled={save.isPending || extra === c.extra_emails}
          onClick={() => save.mutate(c.paused_until)}
        >
          {t('Save')}
        </Button>
        {(c.low || paused) && (
          <Button
            variant='outline'
            disabled={save.isPending}
            onClick={() =>
              save.mutate(
                paused
                  ? 0
                  : Math.floor(Date.now() / 1000) + REPLY_PAUSE_DAYS * 86400
              )
            }
          >
            {paused
              ? t('Resume reminders')
              : t('Customer replied: pause {{days}} days', {
                  days: REPLY_PAUSE_DAYS,
                })}
          </Button>
        )}
        <Button
          variant='ghost'
          disabled={sample.isPending}
          onClick={() => sample.mutate()}
        >
          {t('Send me a sample')}
        </Button>
      </div>
    </li>
  )
}

export function BalanceRemindersDialog(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()
  const { data, error } = useQuery({
    queryKey: REMINDERS_KEY,
    queryFn: getBalanceReminders,
    enabled: props.open,
  })
  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogContent className='max-h-[92vh] overflow-y-auto sm:max-w-3xl'>
        <DialogHeader>
          <DialogTitle>{t('Balance reminders')}</DialogTitle>
          <DialogDescription>
            {t(
              'When a customer has this share of their last top-up balance left, we email them at once, then every day until they top up or you mark them as replied. You get a copy.'
            )}
          </DialogDescription>
        </DialogHeader>
        {error && <p className='text-destructive text-sm'>{error.message}</p>}
        {data && (
          <div className='space-y-4'>
            {!data.host_can_send && (
              <p className='rounded-md border p-3 text-sm'>
                {t(
                  'This server does not email customers. Only samples to you are sent.'
                )}
              </p>
            )}
            <SettingsForm
              key={JSON.stringify(data.settings)}
              settings={data.settings}
            />
            {data.customers.length > 0 && (
              <ul className='divide-y rounded-md border'>
                {data.customers.map((c) => (
                  <CustomerRow
                    key={`${c.tenant_id}:${c.extra_emails}`}
                    customer={c}
                  />
                ))}
              </ul>
            )}
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
