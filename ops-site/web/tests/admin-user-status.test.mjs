import test from 'node:test'
import assert from 'node:assert/strict'
import { partitionAdminUsers } from '../src/features/admin/user-status.ts'

test('enabled and disabled accounts are mutually exclusive, preserve order and include all users', () => {
  const users = [{ ID: 1, Status: 0 }, { ID: 2, Status: 1 }, { ID: 3, Status: 2 }, { ID: 4, Status: 1 }]
  const groups = partitionAdminUsers(users)
  assert.deepEqual(groups.enabled.map(u => u.ID), [2, 4])
  assert.deepEqual(groups.disabled.map(u => u.ID), [1, 3])
  assert.equal(groups.enabled.length + groups.disabled.length, users.length)
  assert.deepEqual(users.map(u => u.ID), [1, 2, 3, 4])
})

test('status changes move accounts between groups and update counts', () => {
  const users = [{ ID: 1, Status: 1 }, { ID: 2, Status: 0 }]
  assert.deepEqual(partitionAdminUsers(users), { enabled: [users[0]], disabled: [users[1]] })
  const updated = users.map(u => u.ID === 1 ? { ...u, Status: 0 } : { ...u, Status: 1 })
  assert.deepEqual(partitionAdminUsers(updated), { enabled: [updated[1]], disabled: [updated[0]] })
})

test('empty lists and empty categories remain valid', () => {
  assert.deepEqual(partitionAdminUsers([]), { enabled: [], disabled: [] })
  assert.deepEqual(partitionAdminUsers([{ Status: 1 }]), { enabled: [{ Status: 1 }], disabled: [] })
  assert.deepEqual(partitionAdminUsers([{ Status: 0 }]), { enabled: [], disabled: [{ Status: 0 }] })
})
