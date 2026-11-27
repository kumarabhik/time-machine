import { McpServer } from '@modelcontextprotocol/server'
import { serveStdio } from '@modelcontextprotocol/server/stdio'

import { apiFromEnvironment } from './api.js'
import { createTimeMachineServer } from './server.js'

serveStdio(() => {
  const server: McpServer = createTimeMachineServer(apiFromEnvironment())
  return server
})
