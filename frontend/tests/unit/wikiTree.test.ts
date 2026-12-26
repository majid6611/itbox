import { mount, RouterLinkStub } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import WikiTreeNode from '../../src/components/WikiTreeNode.vue'

const node = {
  name: 'handbook',
  fullPath: 'handbook',
  children: [{ name: 'new-starter', fullPath: 'handbook/new-starter', children: [], page: { id: 1, path: 'handbook/new-starter', title: 'Your first week' } }],
}

describe('wiki page list', () => {
  it('shows a page by its title, and a folder with no page by its path name', () => {
    const list = mount(WikiTreeNode, { props: { node, activePath: '' }, global: { stubs: { RouterLink: RouterLinkStub } } })
    expect(list.findComponent(RouterLinkStub).text()).toBe('Your first week')
    expect(list.find('.folder').text()).toBe('handbook')
  })
})
