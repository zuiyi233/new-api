import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import { getSafeAuthRedirect, isServerHandledRedirect } from './redirect.ts'

describe('auth redirect validation', () => {
  test('keeps same-origin authorize redirects with query parameters', () => {
    const redirect =
      '/oauth/authorize?client_id=miaowu&redirect_uri=https%3A%2F%2Fmiaowu.example%2Fcallback&state=opaque'

    assert.equal(getSafeAuthRedirect(redirect), redirect)
    assert.equal(isServerHandledRedirect(redirect), true)
  })

  test('allows dashboard redirects', () => {
    assert.equal(getSafeAuthRedirect('/dashboard'), '/dashboard')
    assert.equal(
      getSafeAuthRedirect('/dashboard/profile'),
      '/dashboard/profile'
    )
    assert.equal(isServerHandledRedirect('/dashboard'), false)
  })

  test('allows same-origin app redirects', () => {
    assert.equal(getSafeAuthRedirect('/channels'), '/channels')
    assert.equal(
      getSafeAuthRedirect('/keys?status=active#top'),
      '/keys?status=active#top'
    )
    assert.equal(
      getSafeAuthRedirect('http://new-api.local/channels/12?tab=egress'),
      '/channels/12?tab=egress'
    )
  })

  test('drops external and script redirects', () => {
    assert.equal(getSafeAuthRedirect('https://evil.com'), undefined)
    assert.equal(getSafeAuthRedirect('//evil.com'), undefined)
    assert.equal(getSafeAuthRedirect('javascript:alert(1)'), undefined)
  })

  test('drops external redirects supplied through the OAuth callback query', () => {
    assert.equal(getSafeAuthRedirect('https://evil.com/phishing'), undefined)
    assert.equal(getSafeAuthRedirect('//evil.com/phishing'), undefined)
  })

  test('drops auth, api, and asset redirects that are not login destinations', () => {
    assert.equal(getSafeAuthRedirect('/oauth/callback'), undefined)
    assert.equal(getSafeAuthRedirect('/api/user/self'), undefined)
    assert.equal(getSafeAuthRedirect('/static/js/app.js'), undefined)
    assert.equal(getSafeAuthRedirect('/sign-in'), undefined)
  })
})
