<template>
  <PhoneWorkspace v-if="auth.user?.id" :key="`${auth.user.id}-${generation}`" :user-id="auth.user.id" @restart="generation++" />
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useAuthStore } from '@/stores'
import PhoneWorkspace from '@/phone/PhoneWorkspace.vue'
const auth = useAuthStore()
const generation = ref(0)
</script>
