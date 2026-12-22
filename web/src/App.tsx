import React from 'react';
import { MoniProvider } from './store/useMoniStore';
import { isNativeWebViewMode } from './lib/mode';
import { MenuBar } from './components/MenuBar';
import { Popover } from './components/Popover';
import { ToastStack } from './components/ToastStack';
import { OnboardingWizard } from './components/OnboardingWizard';
import { SettingsModal } from './components/SettingsModal';
import { LogViewerModal } from './components/LogViewerModal';
import { ConfirmActionModal } from './components/ConfirmActionModal';
import { ProUpgradeModal } from './components/ProUpgradeModal';

const MoniShell: React.FC = () => {
  const nativeMode = isNativeWebViewMode();

  return (
    <div
      className={
        nativeMode
          ? 'w-full h-screen overflow-hidden'
          : 'min-h-screen w-full relative overflow-hidden'
      }
      style={nativeMode ? undefined : { background: 'var(--bg-desktop)' }}
    >
      {!nativeMode && <MenuBar />}
      <Popover />
      {!nativeMode && <ToastStack />}
      <OnboardingWizard />
      <SettingsModal />
      <LogViewerModal />
      <ConfirmActionModal />
      <ProUpgradeModal />
    </div>
  );
};

export const App: React.FC = () => (
  <MoniProvider>
    <MoniShell />
  </MoniProvider>
);

export default App;
