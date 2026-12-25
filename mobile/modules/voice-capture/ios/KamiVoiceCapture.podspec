Pod::Spec.new do |s|
  s.name = 'KamiVoiceCapture'
  s.version = '1.0.0'
  s.summary = 'Microphone PCM capture for Host dictation'
  s.description = s.summary
  s.license = 'AGPL-3.0-or-later'
  s.author = 'Kami contributors'
  s.homepage = 'https://github.com/danduma/kami'
  s.platforms = { :ios => '16.4' }
  s.source = { :git => s.homepage }
  s.static_framework = true
  s.swift_version = '5.9'
  s.dependency 'ExpoModulesCore'
  s.frameworks = 'AVFoundation'
  s.source_files = '**/*.swift'
end
