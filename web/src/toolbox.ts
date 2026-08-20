import { mount } from 'svelte';
import ToolboxApp from './ToolboxApp.svelte';
import './toolbox.css';

const target = document.getElementById('toolbox-app');

if (!target) {
  throw new Error('Missing #toolbox-app mount target');
}

mount(ToolboxApp, { target });
