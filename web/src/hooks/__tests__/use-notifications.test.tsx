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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useNotificationStore } from '@/stores/notification-store'

import { useNotifications } from '../use-notifications'

const ANNOUNCEMENTS = [
  { id: 1, content: 'First announcement' },
  { id: 2, content: 'Second announcement' },
]

interface NotificationFixture {
  notice?: string | null
  announcements?: Record<string, unknown>[] | null
  announcementsEnabled?: boolean
}

let queryClient: QueryClient

beforeEach(() => {
  localStorage.clear()
  useNotificationStore.setState({
    lastReadNotice: '',
    readAnnouncementKeys: [],
    closedUntilDate: null,
  })
  queryClient = new QueryClient({
    defaultOptions: {
      queries: { enabled: false, retry: false, gcTime: Infinity },
    },
  })
  vi.spyOn(api, 'get').mockRejectedValue(new Error('Unexpected API request'))
})

afterEach(() => {
  cleanup()
  queryClient.clear()
  useNotificationStore.setState({
    lastReadNotice: '',
    readAnnouncementKeys: [],
    closedUntilDate: null,
  })
  localStorage.clear()
  vi.restoreAllMocks()
})

function renderNotifications(options: NotificationFixture = {}) {
  queryClient.setQueryData(['notice'], {
    success: true,
    data: options.notice,
  })
  queryClient.setQueryData(['status'], {
    announcements_enabled: options.announcementsEnabled ?? true,
    announcements: options.announcements,
  })

  function Wrapper(props: { children: ReactNode }) {
    return (
      <QueryClientProvider client={queryClient}>
        {props.children}
      </QueryClientProvider>
    )
  }

  return renderHook(() => useNotifications(), { wrapper: Wrapper })
}

describe('useNotifications unread counts', () => {
  it('immediately updates counts when the store marks announcements read without refreshing data', () => {
    const { result } = renderNotifications({
      notice: 'System notice',
      announcements: ANNOUNCEMENTS,
    })
    const unchangedAnnouncements = result.current.announcements
    expect(result.current.unreadCount).toBe(3)

    act(() => {
      useNotificationStore.getState().markAnnouncementsRead(['id:1'])
    })

    expect(result.current.unreadAnnouncementsCount).toBe(1)
    expect(result.current.unreadNoticeCount).toBe(1)
    expect(result.current.unreadCount).toBe(2)
    expect(result.current.announcements).toBe(unchangedAnnouncements)

    act(() => {
      useNotificationStore.getState().markAnnouncementsRead(['id:2'])
    })

    expect(result.current.unreadAnnouncementsCount).toBe(0)
    expect(result.current.unreadCount).toBe(1)
    expect(result.current.announcements).toBe(unchangedAnnouncements)
    expect(api.get).not.toHaveBeenCalled()
  })

  it('clears announcement counts when opening their tab after the notice is already read', () => {
    useNotificationStore.getState().markNoticeRead('System notice')
    const { result } = renderNotifications({
      notice: 'System notice',
      announcements: ANNOUNCEMENTS,
    })
    expect(result.current.unreadCount).toBe(2)

    act(() => result.current.openPopover('announcements'))

    expect(result.current.unreadAnnouncementsCount).toBe(0)
    expect(result.current.unreadCount).toBe(0)
    expect(result.current.popoverOpen).toBe(true)
    expect(result.current.activeTab).toBe('announcements')
  })

  it('clears announcement counts when switching from the notice tab without a data refresh', () => {
    const { result } = renderNotifications({
      notice: 'System notice',
      announcements: ANNOUNCEMENTS,
    })

    act(() => result.current.setPopoverOpen(true))
    expect(result.current.unreadNoticeCount).toBe(0)
    expect(result.current.unreadAnnouncementsCount).toBe(2)

    act(() => result.current.setActiveTab('announcements'))

    expect(result.current.unreadCount).toBe(0)
    expect(result.current.activeTab).toBe('announcements')
    expect(result.current.popoverOpen).toBe(true)

    act(() => result.current.setPopoverOpen(false))
    expect(result.current.popoverOpen).toBe(false)
    act(() => result.current.setPopoverOpen(true))
    expect(result.current.unreadCount).toBe(0)
    act(() => result.current.closePopover())
    expect(result.current.popoverOpen).toBe(false)
  })

  it('preserves notice count updates when the store marks a notice read', () => {
    const { result } = renderNotifications({
      notice: '  System notice  ',
      announcements: ANNOUNCEMENTS,
    })
    expect(result.current.notice).toBe('System notice')

    act(() => useNotificationStore.getState().markNoticeRead('System notice'))

    expect(result.current.unreadNoticeCount).toBe(0)
    expect(result.current.unreadAnnouncementsCount).toBe(2)
    expect(result.current.unreadCount).toBe(2)
  })

  it('counts a changed notice as unread after refetching the actual notice query', async () => {
    useNotificationStore.getState().markNoticeRead('Original notice')
    const { result } = renderNotifications({ notice: 'Original notice' })
    expect(result.current.unreadNoticeCount).toBe(0)
    vi.mocked(api.get).mockResolvedValueOnce({
      data: { success: true, data: 'Updated notice' },
    })

    await act(async () => {
      await result.current.refetchNotice()
    })

    await waitFor(() => expect(result.current.unreadNoticeCount).toBe(1))
    expect(result.current.notice).toBe('Updated notice')
    expect(result.current.unreadCount).toBe(1)
  })

  it('preserves count updates when announcements are added and removed from query data', async () => {
    useNotificationStore.getState().markAnnouncementsRead(['id:1'])
    const { result } = renderNotifications({ announcements: ANNOUNCEMENTS })
    expect(result.current.unreadAnnouncementsCount).toBe(1)

    act(() => {
      queryClient.setQueryData(['status'], {
        announcements_enabled: true,
        announcements: [
          ...ANNOUNCEMENTS,
          { id: 3, content: 'New announcement' },
        ],
      })
    })
    await waitFor(() => expect(result.current.unreadAnnouncementsCount).toBe(2))
    expect(result.current.unreadCount).toBe(2)

    act(() => {
      queryClient.setQueryData(['status'], {
        announcements_enabled: true,
        announcements: [ANNOUNCEMENTS[0]],
      })
    })
    await waitFor(() => expect(result.current.unreadCount).toBe(0))
  })

  it('does not double-count duplicate read keys or treat unrelated keys as read', () => {
    const { result } = renderNotifications({ announcements: ANNOUNCEMENTS })

    act(() => {
      useNotificationStore.getState().markAnnouncementsRead(['id:1', 'id:1'])
      useNotificationStore.getState().markAnnouncementsRead(['id:999'])
    })

    expect(result.current.unreadAnnouncementsCount).toBe(1)
    expect(result.current.unreadCount).toBe(1)
  })

  it.each([
    { notice: '', announcements: [] },
    { notice: null, announcements: null },
    {},
  ])(
    'returns zero unread counts for empty or missing notification data (%j)',
    (fixture) => {
      const { result } = renderNotifications(fixture)

      expect(result.current.unreadNoticeCount).toBe(0)
      expect(result.current.unreadAnnouncementsCount).toBe(0)
      expect(result.current.unreadCount).toBe(0)
      expect(result.current.loading).toBe(false)
      act(() => result.current.openPopover('announcements'))
      expect(result.current.unreadCount).toBe(0)
    }
  )

  it('excludes disabled announcements while continuing to count unread notices', () => {
    const { result } = renderNotifications({
      notice: 'System notice',
      announcements: ANNOUNCEMENTS,
      announcementsEnabled: false,
    })

    expect(result.current.announcements).toEqual([])
    expect(result.current.unreadNoticeCount).toBe(1)
    expect(result.current.unreadAnnouncementsCount).toBe(0)
    expect(result.current.unreadCount).toBe(1)
  })

  it('keeps announcement counts available when the notice request fails', async () => {
    const { result } = renderNotifications({ announcements: ANNOUNCEMENTS })

    await act(async () => {
      const response = await result.current.refetchNotice()
      expect(response.isError).toBe(true)
    })

    expect(result.current.notice).toBe('')
    expect(result.current.unreadNoticeCount).toBe(0)
    expect(result.current.unreadAnnouncementsCount).toBe(2)
    expect(result.current.unreadCount).toBe(2)
  })

  it('marks announcements without ids read and counts later content edits as unread', async () => {
    const announcement = {
      publishDate: '2026-12-01',
      content: 'Unicode update: 公告',
      extra: 'Additional details',
      type: 'info',
      title: 'Release',
      link: '/release',
    }
    const { result } = renderNotifications({
      announcements: [announcement, {}],
    })
    expect(result.current.unreadCount).toBe(2)

    act(() => result.current.setActiveTab('announcements'))
    expect(result.current.unreadAnnouncementsCount).toBe(0)

    act(() => {
      queryClient.setQueryData(['status'], {
        announcements_enabled: true,
        announcements: [
          { ...announcement, content: 'Edited announcement' },
          {},
        ],
      })
    })
    await waitFor(() => expect(result.current.unreadAnnouncementsCount).toBe(1))
    expect(result.current.unreadCount).toBe(1)
  })
})
