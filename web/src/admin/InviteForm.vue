<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { zulip, ZulipError } from '../api/zulip'
import { focusError } from '../app/focus'
import { groupName, sorted, type Group } from '../people/groups'
import { problemOf } from '../people/invitations'
import { roleName, roles } from '../people/roles'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextArea from '../ui/TextArea.vue'

// Invites people by their address, or makes a link that several people can use.
const props = defineProps<{ groups: readonly Group[] }>()
const emit = defineEmits<{ saved: [skipped: string]; link: [link: string] }>()
const { t, locale } = useI18n()
const session = useSessionStore()
const open = ref(false)
const shared = ref(false)
const addresses = ref('')
const role = ref(String(roles.member))
const days = ref('10')
const chosen = ref<number[]>([])
const group = ref('')
const addressError = ref('')
const error = ref('')
/** The addresses that an error is about. */
const about = ref('')
const busy = ref(false)
const dirty = computed(() => !!addresses.value || !!chosen.value.length || role.value !== String(roles.member) || days.value !== '10')
// Whoever gets hold of a shared link can use it, so it never gives much.
const roleOptions = computed(() => Object.values(roles).filter((r) => shared.value ? r >= roles.moderator : session.owner || r !== roles.owner).map((r) => ({ value: String(r), label: t(roleName(r)) })))
const dayOptions = computed(() => {
  const format = new Intl.NumberFormat(locale.value, { style: 'unit', unit: 'day', unitDisplay: 'long' })
  return [...[1, 3, 10, 30].map((n) => ({ value: String(n), label: format.format(n) })), { value: '', label: t('invitations.never') }]
})
const list = computed(() => sorted(props.groups.filter((g) => chosen.value.includes(g.id)), locale.value))
const choices = computed(() => sorted(props.groups.filter((g) => !chosen.value.includes(g.id)), locale.value).map((g) => ({ value: String(g.id), label: groupName(g, t) })))

function begin(link: boolean) {
  if (busy.value) return
  shared.value = link
  addresses.value = group.value = addressError.value = error.value = about.value = ''
  role.value = String(roles.member)
  days.value = '10'
  chosen.value = []
  open.value = true
}
defineExpose({ begin })

function add(id: string) {
  chosen.value.push(Number(id))
  group.value = ''
}

async function save() {
  if (busy.value) return
  error.value = addressError.value = about.value = ''
  if (!shared.value && !addresses.value.trim()) {
    addressError.value = 'invitations.missing'
    return focusError('#invite-form')
  }
  const values = {
    invite_as: Number(role.value) as 400, invite_expires_in_minutes: days.value ? Number(days.value) * 24 * 60 : null, stream_ids: [], group_ids: chosen.value,
    include_realm_default_subscriptions: true,
  }
  busy.value = true
  try {
    if (shared.value) {
      const { invite_link: link } = await zulip('post', '/invites/multiuse', { values })
      open.value = false
      emit('link', link ?? '')
    } else {
      await zulip('post', '/invites', { values: { ...values, invitee_emails: addresses.value } })
      open.value = false
      emit('saved', '')
    }
  } catch (e) {
    const problem = problemOf(e)
    about.value = problem.addresses
    if (e instanceof ZulipError && e.data.sent_invitations === true) {
      open.value = false
      emit('saved', problem.addresses)
    } else if (problem.field) {
      addressError.value = problem.key
      void focusError('#invite-form')
    } else error.value = problem.key
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <AppDialog v-model:open="open" :title="t(shared ? 'invitations.makeLink' : 'invitations.invite')" :dirty="dirty">
    <form id="invite-form" novalidate @submit.prevent="save">
      <p v-if="shared" class="mb-3">{{ t('invitations.sharedText') }}</p>
      <p v-else-if="!session.email" class="mb-3">{{ t('invitations.noEmail') }}</p>
      <FormField v-if="!shared" :label="t('invitations.addresses')" :hint="t('invitations.addressesHint')" :error="addressError && t(addressError, { addresses: about })"><TextArea v-model="addresses" dir="ltr" /></FormField>
      <FormField :label="t('people.role')"><SelectInput v-model="role" :options="roleOptions" /></FormField>
      <FormField :label="t('invitations.ends')"><SelectInput v-model="days" :options="dayOptions" /></FormField>
      <template v-if="groups.length">
        <FormField :label="t('groups.title')"><SearchInput v-model="group" :options="choices" @choose="add($event.value)" /></FormField>
        <ul v-if="list.length" :aria-label="t('groups.title')" class="mb-3">
          <li v-for="g in list" :key="g.id" class="flex items-center gap-2 border-t border-hair py-2 wrap-anywhere">
            <bdi :id="`invite-group-${g.id}`" class="min-w-0 grow">{{ groupName(g, t) }}</bdi>
            <AppButton :aria-describedby="`invite-group-${g.id}`" @click="chosen = chosen.filter((id) => id !== g.id)">{{ t('groups.remove') }}</AppButton>
          </li>
        </ul>
      </template>
      <p role="alert" class="text-accent wrap-anywhere">{{ error && t(error, { addresses: about }) }}</p>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" form="invite-form" variant="primary" :busy="busy">{{ t(shared ? 'invitations.makeLink' : 'invitations.invite') }}</AppButton>
    </template>
  </AppDialog>
</template>
